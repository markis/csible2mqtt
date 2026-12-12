package decoder

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"csible2mqtt/internal/ble"
	"csible2mqtt/internal/config"
)

// Legacy session errors.
var (
	ErrLegacyTimeout = errors.New("timed out waiting for a legacy valve packet")
)

// legacyPollSecondsDefault is the default Legacy View poll interval.
const legacyPollSecondsDefault = 60

// entityFirmwareVersion is the firmware version entity key, shared by
// both protocol snapshots.
const entityFirmwareVersion = "firmware_version"

// runLegacySession runs one Legacy View poll cycle over a dedicated BLE
// connection: hello handshake, password login, a single get-data round
// trip, then the poll interval elapses before the supervisor reconnects
// for the next poll. The reference client (pycsmeter) uses the same
// connect-read-disconnect pattern; Legacy View valves stop accepting
// writes after an idle period, so long-lived connections are unreliable.
func runLegacySession(
	ctx context.Context,
	device ble.Device,
	deviceAddr string,
	deviceCfg *config.DeviceConfig,
	logger *slog.Logger,
	emit emitFunc,
) error {
	frames := newNotificationPump(logger, deviceAddr)
	defer frames.close()
	if err := device.SubscribeNotifications(frames.callback); err != nil {
		return fmt.Errorf("failed to subscribe to notifications: %w", err)
	}

	logger.Info("Legacy session started", "address", deviceAddr)

	// Hello handshake: the valve answers with its seed, firmware version,
	// and serial number.
	if err := device.WriteWithoutResponse(legacyHelloPacket); err != nil {
		return fmt.Errorf("failed to send hello: %w", err)
	}
	helloData, err := waitLegacyPacket(ctx, frames.channel())
	if err != nil {
		return fmt.Errorf("hello handshake failed: %w", err)
	}
	hello, helloErr := parseLegacyHello(helloData)
	if helloErr != nil {
		return fmt.Errorf("hello handshake failed: %w", helloErr)
	}
	logger.Info("Legacy hello received",
		"address", deviceAddr,
		"version", fmt.Sprintf("%d.%02d", hello.majorVersion, hello.minorVersion),
		"serial", hello.serial)

	// Login with the valve PIN; the valve answers with the authenticated
	// hello.
	login := buildLegacyLoginPacket(hello.seed, parseLegacyPin(deviceCfg.Password))
	if err := device.WriteWithoutResponse(login); err != nil {
		return fmt.Errorf("failed to send login: %w", err)
	}
	loginData, waitErr := waitLegacyPacket(ctx, frames.channel())
	if waitErr != nil {
		return fmt.Errorf("login failed: %w", waitErr)
	}
	loginHello, loginErr := parseLegacyHello(loginData)
	if loginErr != nil {
		return fmt.Errorf("login failed: %w", loginErr)
	}
	if !loginHello.authenticated {
		return fmt.Errorf("%w: %s", ErrLegacyAuthenticated, deviceAddr)
	}
	logger.Info("Legacy login accepted", "address", deviceAddr)

	// One get-data round trip per connection.
	dashboard, advanced, history, pollErr := legacyPoll(ctx, device, frames.channel(), logger)
	if pollErr != nil {
		return fmt.Errorf("poll failed: %w", pollErr)
	}

	firmware := fmt.Sprintf("%d.%02d", hello.majorVersion, hello.minorVersion)
	emit(legacySnapshot(&dashboard, &advanced, history, firmware), legacyAttributes(hello, &dashboard, history))
	logger.Info("Legacy poll complete")

	// Hold the connection for the poll interval so the next cycle starts on
	// schedule, then end the session cleanly so the supervisor reconnects.
	if !sleepContext(ctx, legacyPollInterval(deviceCfg)) {
		return fmt.Errorf("legacy session canceled: %w", ctx.Err())
	}
	return nil
}

// legacyPoll performs one get-data round trip: writes the get-data request
// and collects the dashboard, advanced, and history packets.
func legacyPoll(
	ctx context.Context,
	device ble.Device,
	frames <-chan []byte,
	logger *slog.Logger,
) (legacyDashboard, legacyAdvanced, []byte, error) {
	// An acknowledged write keeps CoreBluetooth's flow control happy on
	// long-lived connections; write-without-response stalls after idle
	// periods on some stacks.
	if err := device.Write(legacyGetDataPacket); err != nil {
		return legacyDashboard{}, legacyAdvanced{}, nil, fmt.Errorf("failed to request data: %w", err)
	}

	dashboardData, err := waitLegacyPacket(ctx, frames)
	if err != nil {
		return legacyDashboard{}, legacyAdvanced{}, nil, err
	}
	dashboard, err := parseLegacyDashboard(dashboardData)
	if err != nil {
		return legacyDashboard{}, legacyAdvanced{}, nil, err
	}

	advancedData, advWaitErr := waitLegacyPacket(ctx, frames)
	if advWaitErr != nil {
		return legacyDashboard{}, legacyAdvanced{}, nil, advWaitErr
	}
	advanced, advErr := parseLegacyAdvanced(advancedData)
	if advErr != nil {
		return legacyDashboard{}, legacyAdvanced{}, nil, advErr
	}

	chunks := make([][]byte, 0, legacyHistoryChunks)
	for range legacyHistoryChunks {
		chunk, chunkErr := waitLegacyPacket(ctx, frames)
		if chunkErr != nil {
			return legacyDashboard{}, legacyAdvanced{}, nil, chunkErr
		}
		chunks = append(chunks, chunk)
	}
	history, historyErr := parseLegacyHistory(chunks)
	if historyErr != nil {
		return legacyDashboard{}, legacyAdvanced{}, nil, historyErr
	}

	logger.Debug("Legacy poll complete")
	return dashboard, advanced, history, nil
}

// waitLegacyPacket waits for the next notification frame.
func waitLegacyPacket(ctx context.Context, notifications <-chan []byte) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("legacy wait canceled: %w", ctx.Err())
	case <-time.After(legacyPacketTimeout):
		return nil, ErrLegacyTimeout
	case data, ok := <-notifications:
		if !ok {
			return nil, ErrLegacyTimeout
		}
		return data, nil
	}
}

// sleepContext sleeps for the given duration, reporting false when the
// context ended first.
func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// legacyPollInterval returns the configured poll interval.
func legacyPollInterval(deviceCfg *config.DeviceConfig) time.Duration {
	if deviceCfg.PollSeconds < 1 {
		return legacyPollSecondsDefault * time.Second
	}
	return time.Duration(deviceCfg.PollSeconds) * time.Second
}

// parseLegacyPin converts the configured password to the numeric PIN.
func parseLegacyPin(password string) int {
	pin := 0
	for _, r := range password {
		if r < '0' || r > '9' {
			continue
		}
		pin = pin*10 + int(r-'0')
	}
	return pin
}

// legacySnapshot builds the entity snapshot from one poll. The firmware
// version comes from the hello response, not the poll packets.
func legacySnapshot(dashboard *legacyDashboard, advanced *legacyAdvanced, history []byte, firmware string) map[string]any {
	usedYesterday := 0.0
	if len(history) > 0 {
		usedYesterday = float64(history[0]) * 10.0
	}

	return map[string]any{
		"time":                 formatLegacyClock(dashboard.hour, dashboard.minute),
		entityFirmwareVersion:  firmware,
		"battery_voltage":      roundTo(dashboard.batteryVoltage, 2),
		"current_flow":         roundTo(dashboard.currentFlow, 2),
		"soft_water_remaining": dashboard.softWaterRemaining,
		"treated_usage_today":  dashboard.treatedUsageToday,
		"peak_flow_today":      roundTo(dashboard.peakFlowToday, 2),
		"water_hardness":       dashboard.waterHardness,
		"regen_time":           formatLegacyClock(dashboard.regenHour, 0),
		"regen_days":           advanced.regenDays,
		"days_to_regen":        advanced.daysToRegen,
		"water_used_yesterday": usedYesterday,
	}
}

// legacyAttributes builds the attributes map from one poll.
func legacyAttributes(hello legacyHelloResponse, dashboard *legacyDashboard, history []byte) map[string]any {
	attrs := map[string]any{
		"serial_number":       hello.serial,
		entityFirmwareVersion: fmt.Sprintf("%d.%02d", hello.majorVersion, hello.minorVersion),
		"battery_adc":         dashboard.batteryADC,
		"hour_pm":             dashboard.hourPM,
		"history_days":        len(history),
	}

	// Daily usage history, newest first (index 0 is yesterday).
	yesterday := time.Now().AddDate(0, 0, -1)
	usage := make([]map[string]any, 0, len(history))
	for i, entry := range history {
		usage = append(usage, map[string]any{
			"date":    yesterday.AddDate(0, 0, -i).Format("2006-01-02"),
			"gallons": float64(entry) * 10.0,
		})
	}
	attrs["water_usage_history"] = usage

	return attrs
}

// formatLegacyClock renders a 24-hour time as a 12-hour clock string.
func formatLegacyClock(hour, minute int) string {
	ampm := "AM"
	h12 := hour % 12
	if h12 == 0 {
		h12 = 12
	}
	if hour >= 12 {
		ampm = "PM"
	}
	return fmt.Sprintf("%d:%02d %s", h12, minute, ampm)
}

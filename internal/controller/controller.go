// Package controller manages the application lifecycle and coordinates all components.
package controller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"csible2mqtt/internal/ble"
	"csible2mqtt/internal/config"
	"csible2mqtt/internal/decoder"
	"csible2mqtt/internal/discovery"
	"csible2mqtt/internal/mqtt"
	"csible2mqtt/pkg/version"
)

// Static errors.
var (
	ErrDeviceNotFound = errors.New("device not found in configuration")
)

// Controller manages the application lifecycle and coordinates all components.
type Controller struct {
	config     *config.Config
	mqttClient mqtt.Client
	decoder    *decoder.Decoder

	cancel context.CancelFunc

	// Protocol tracking: discovery is only published once the device's
	// generation is known, and later republishes reuse it.
	protocolMu     sync.RWMutex
	knownProtocols map[string]string

	// Cached values
	healthCheckFile string // Cached HEALTHCHECK_FILE env var

	logger *slog.Logger
}

// New creates a new controller instance.
func New(cfg *config.Config, logger *slog.Logger) (*Controller, error) {
	if logger == nil {
		logger = slog.Default()
	}

	// Setup the BLE device source (hardware access).
	source, err := ble.NewManager(logger)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize Bluetooth: %w", err)
	}

	controller := &Controller{
		config:          cfg,
		knownProtocols:  make(map[string]string),
		healthCheckFile: os.Getenv("HEALTHCHECK_FILE"), // Cache at startup
		logger:          logger,
	}

	// Setup MQTT client
	mqttConfig := mqtt.ClientConfig{
		Host:        cfg.MQTT.Host,
		Port:        cfg.MQTT.Port,
		Username:    cfg.MQTT.User,
		Password:    cfg.MQTT.Password,
		ClientID:    fmt.Sprintf("csible2mqtt-%d", time.Now().Unix()),
		TLSEnabled:  cfg.MQTT.TLS.Enabled,
		TLSInsecure: cfg.MQTT.TLS.Insecure,
		TLSCA:       cfg.MQTT.TLS.CA,
		TLSCert:     cfg.MQTT.TLS.Cert,
		TLSKey:      cfg.MQTT.TLS.Keyfile,
		WillTopic:   discovery.GenerateStatusTopic(cfg.MQTT.BaseTopic),
		WillPayload: "offline",
		WillQoS:     1,
		WillRetain:  true,
	}

	controller.mqttClient, err = mqtt.NewClient(&mqttConfig, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create MQTT client: %w", err)
	}

	// Setup decoder (BLE protocol and per-device supervision)
	controller.decoder = decoder.NewDecoder(cfg, source, logger)

	// Refresh the health check heartbeat on every successful device
	// (re-)acquisition, so a recovered device is observable before the next
	// state update. Failed acquisition attempts never touch it.
	controller.decoder.SetOnDeviceAcquired(func() {
		if err := controller.writeHealthCheck(); err != nil {
			logger.Warn("Failed to write health check after device acquisition", "error", err)
		}
	})

	return controller, nil
}

// Run starts the main application.
func (c *Controller) Run() error {
	c.logger.Info("Starting csible2mqtt", "version", version.Version)

	// Create context for the application
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel

	// Setup signal handling
	c.setupSignalHandling(ctx)

	// Set up MQTT handlers before connecting so onConnect fires on initial connection
	c.setupMQTTHandlers()

	// Connect to MQTT
	if err := c.mqttClient.Connect(); err != nil {
		return fmt.Errorf("failed to connect to MQTT: %w", err)
	}

	// Subscribe to Home Assistant status topic for restart detection
	// This triggers publishDiscovery() if HA has a retained "online" status,
	// but that's fine - discovery messages are idempotent (retained, overwritten)
	if err := c.mqttClient.Subscribe(c.config.MQTT.HomeAssistant.StatusTopic, 1, c.handleHAStatus); err != nil {
		c.logger.Warn("Failed to subscribe to HA status topic", "topic", c.config.MQTT.HomeAssistant.StatusTopic, "error", err)
	}

	// Publish initial status (retained so subscribers see current state)
	statusTopic := discovery.GenerateStatusTopic(c.config.MQTT.BaseTopic)
	if err := c.mqttClient.Publish(statusTopic, "online", 1, true); err != nil {
		c.logger.Warn("Failed to publish online status", "error", err)
	}

	// Start the main loop
	return c.mainLoop(ctx)
}

// Shutdown performs graceful shutdown.
func (c *Controller) Shutdown() {
	c.logger.Info("Shutting down csible2mqtt...")

	// Cancel context to signal shutdown
	c.cancel()

	// Publish offline status (retained so subscribers see current state)
	statusTopic := discovery.GenerateStatusTopic(c.config.MQTT.BaseTopic)
	if c.mqttClient.IsConnected() {
		if err := c.mqttClient.Publish(statusTopic, "offline", 1, true); err != nil {
			c.logger.Debug("Failed to publish offline status", "error", err)
		}
	}

	// Stop decoder (which disconnects all BLE sessions)
	if c.decoder != nil {
		if err := c.decoder.Stop(); err != nil {
			c.logger.Debug("Error stopping decoder", "error", err)
		}
	}

	// Disconnect MQTT
	if c.mqttClient != nil {
		c.mqttClient.Disconnect()
	}

	c.logger.Info("Shutdown complete")
}

// setupSignalHandling sets up signal handlers for graceful shutdown.
func (c *Controller) setupSignalHandling(ctx context.Context) {
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		defer signal.Stop(sigChan)
		select {
		case sig := <-sigChan:
			c.logger.Info("Received signal", "signal", sig)
			c.Shutdown()
		case <-ctx.Done():
			return
		}
	}()
}

// setupMQTTHandlers configures MQTT event handlers.
func (c *Controller) setupMQTTHandlers() {
	c.mqttClient.SetOnConnectHandler(func() {
		// A broker disconnect fires the last will, publishing a retained
		// "offline" that marks every entity unavailable. Every
		// (re)connect must re-assert availability first, or entities stay
		// unavailable until the next app restart even though data keeps
		// flowing.
		statusTopic := discovery.GenerateStatusTopic(c.config.MQTT.BaseTopic)
		if err := c.mqttClient.Publish(statusTopic, "online", 1, true); err != nil {
			c.logger.Warn("Failed to re-assert online status", "error", err)
		} else {
			c.logger.Info("MQTT connected; availability re-asserted")
		}

		// Re-publish discovery on reconnect.
		c.publishDiscovery()
	})

	c.mqttClient.SetOnConnectionLostHandler(func(err error) {
		c.logger.Warn("MQTT connection lost", "error", err)
	})
}

// mainLoop runs the main application loop.
// It blocks on decoder channels instead of polling, reducing CPU usage.
func (c *Controller) mainLoop(ctx context.Context) error {
	// Ticker for periodic tasks (sleep check, process health)
	sleepCheckTicker := time.NewTicker(5 * time.Second)
	defer sleepCheckTicker.Stop()

	// Start the decoder initially
	if err := c.ensureProcessesRunning(ctx); err != nil {
		c.logger.Error("Failed to start decoder", "error", err)
		return err
	}

	for {
		// Get channels from decoder (may be recreated after sleep)
		msgChan, errChan, doneChan := c.decoder.Channels()

		select {
		case <-ctx.Done():
			return nil
		case msg := <-msgChan:
			c.handleMessage(msg)
		case err := <-errChan:
			c.handleDecoderError(ctx, err)
		case <-doneChan:
			c.handleDecoderStopped(ctx)
		case <-sleepCheckTicker.C:
			c.handlePeriodicCheck(ctx)
		}
	}
}

// handleMessage processes an incoming device state update.
func (c *Controller) handleMessage(msg *decoder.Message) {
	if msg == nil {
		return
	}

	if err := c.writeHealthCheck(); err != nil {
		c.logger.Warn("Failed to write health check", "error", err)
	}

	c.logger.Info("Received device update", "device", msg.Config.Name, "address", msg.DeviceID)

	if err := c.processMessage(msg); err != nil {
		c.logger.Error("Failed to process device update", "error", err)
	}
}

// handleDecoderError handles fatal errors from the decoder and attempts recovery.
func (c *Controller) handleDecoderError(ctx context.Context, err error) {
	c.logger.Error("Decoder error", "error", err)

	if stopErr := c.decoder.Stop(); stopErr != nil {
		c.logger.Debug("Error stopping decoder", "error", stopErr)
	}

	if restartErr := c.ensureProcessesRunning(ctx); restartErr != nil {
		c.logger.Error("Failed to restart decoder", "error", restartErr)
	}
}

// handleDecoderStopped handles unexpected decoder stops and attempts restart.
func (c *Controller) handleDecoderStopped(ctx context.Context) {
	if c.shouldSleep() {
		return // Expected stop for sleep mode
	}

	c.logger.Warn("Decoder stopped unexpectedly, restarting...")

	if err := c.ensureProcessesRunning(ctx); err != nil {
		c.logger.Error("Failed to restart decoder", "error", err)
	}
}

// handlePeriodicCheck performs periodic health checks and sleep mode transitions.
func (c *Controller) handlePeriodicCheck(ctx context.Context) {
	if c.shouldSleep() {
		if err := c.enterSleepMode(ctx); err != nil {
			c.logger.Error("Error during sleep mode", "error", err)
		}
		if err := c.ensureProcessesRunning(ctx); err != nil {
			c.logger.Error("Failed to restart decoder after sleep", "error", err)
		}
		return
	}

	if !c.decoder.IsRunning() {
		if err := c.ensureProcessesRunning(ctx); err != nil {
			c.logger.Error("Failed to ensure processes running", "error", err)
		}
	}
}

// ensureProcessesRunning starts/restarts processes if they're not running.
func (c *Controller) ensureProcessesRunning(ctx context.Context) error {
	if !c.decoder.IsRunning() {
		c.logger.Info("Starting decoder with direct BLE access...")
		if err := c.decoder.Start(ctx); err != nil {
			return fmt.Errorf("failed to start decoder: %w", err)
		}
	}

	return nil
}

// writeHealthCheck touches the health check file to update its modification time.
// This is called each time a device update is processed, indicating the system is working.
func (c *Controller) writeHealthCheck() error {
	if c.healthCheckFile == "" {
		// No healthcheck file configured
		return nil
	}

	filePath := filepath.Clean(c.healthCheckFile)
	now := time.Now()

	err := os.Chtimes(filePath, now, now)
	if err == nil {
		c.logger.Debug("Health check file touched", "file", filePath)
		return nil
	}

	if !os.IsNotExist(err) {
		return fmt.Errorf("failed to update health check file: %w", err)
	}

	file, err := os.Create(filePath)
	if err != nil {
		return fmt.Errorf("failed to create health check file: %w", err)
	}
	file.Close()

	c.logger.Debug("Health check file created", "file", filePath)
	return nil
}

// processMessage processes a single device state update from the decoder.
func (c *Controller) processMessage(msg *decoder.Message) error {
	if msg.Config == nil {
		return fmt.Errorf("%w: %s", ErrDeviceNotFound, msg.DeviceID)
	}

	// Create state payload with entity values flattened to the top level
	// (nested "values" collides with the template engine's dict methods).
	statePayload := mqtt.StatePayload{
		Values:   msg.State,
		LastSeen: time.Now().Format(time.RFC3339),
	}

	// Publish state (retained so HA sees last known value after restart)
	stateTopic := discovery.GenerateStateTopic(c.config.MQTT.BaseTopic, msg.DeviceID)
	if err := c.mqttClient.Publish(stateTopic, statePayload.TopLevel(), 1, true); err != nil {
		return fmt.Errorf("failed to publish state: %w", err)
	}

	// Publish attributes (retained so HA sees last known value after restart)
	attributesTopic := discovery.GenerateAttributesTopic(c.config.MQTT.BaseTopic, msg.DeviceID)
	if err := c.mqttClient.Publish(attributesTopic, msg.Attributes, 1, true); err != nil {
		return fmt.Errorf("failed to publish attributes: %w", err)
	}

	// Publish discovery for the resolved address with the device's actual
	// protocol. This is idempotent (retained, overwritten) and covers
	// devices configured without an explicit address.
	c.rememberDeviceProtocol(msg.DeviceID, msg.Protocol)
	c.publishDeviceDiscovery(msg.DeviceID, msg.Protocol, msg.Config)

	return nil
}

// shouldSleep checks if we should enter sleep mode.
func (c *Controller) shouldSleep() bool {
	if c.config.General.SleepFor <= 0 {
		return false
	}

	return c.decoder.AllDevicesReported()
}

// enterSleepMode stops processes, sleeps, and resets counters.
func (c *Controller) enterSleepMode(ctx context.Context) error {
	c.logger.Info("All devices reported, entering sleep mode", "duration", c.config.General.SleepFor)

	// Stop decoder (which disconnects all devices)
	if err := c.decoder.Stop(); err != nil {
		c.logger.Warn("Failed to stop decoder for sleep", "error", err)
	}

	// Reset the reported tracking so sleep re-arms after reconnecting
	c.decoder.ResetReportedStatus()

	// Sleep
	sleepTimer := time.NewTimer(time.Duration(c.config.General.SleepFor) * time.Second)
	defer sleepTimer.Stop()

	select {
	case <-sleepTimer.C:
		c.logger.Info("Sleep complete, resuming operations")
	case <-ctx.Done():
		return nil // Shutdown requested
	}

	return nil
}

// publishDiscovery publishes Home Assistant discovery messages for all
// configured devices whose protocol is known. Publishing before the
// protocol is known would announce the wrong entity set: Home Assistant
// keeps every discovered entity in its registry, so a speculative payload
// leaves permanently unknown entities behind. The first state update
// publishes discovery for the device with the correct set.
func (c *Controller) publishDiscovery() {
	c.logger.Info("Publishing Home Assistant discovery messages")

	for i := range c.config.Devices {
		device := &c.config.Devices[i]
		if device.Address == "" {
			// Address unknown until the device is discovered; discovery is
			// published on the first state update.
			continue
		}
		protocol, ok := c.deviceProtocol(device.Address)
		if !ok {
			// Protocol unknown until the first poll; publishing now would
			// create entities for the wrong device generation.
			continue
		}
		c.publishDeviceDiscovery(device.Address, protocol, device)
	}
}

// deviceProtocol returns the protocol reported by the device at the given
// address, if it has reported yet.
func (c *Controller) deviceProtocol(address string) (string, bool) {
	c.protocolMu.RLock()
	defer c.protocolMu.RUnlock()
	protocol, ok := c.knownProtocols[address]
	return protocol, ok
}

// rememberDeviceProtocol records the protocol a device reported so later
// discovery republishes (reconnects, Home Assistant restarts) use the
// correct entity set.
func (c *Controller) rememberDeviceProtocol(address, protocol string) {
	c.protocolMu.Lock()
	defer c.protocolMu.Unlock()
	c.knownProtocols[address] = protocol
}

// publishDeviceDiscovery publishes the discovery payload for one device.
func (c *Controller) publishDeviceDiscovery(address, protocol string, device *config.DeviceConfig) {
	deviceConfig := *device
	deviceConfig.Address = address
	payload := discovery.GenerateDiscoveryPayload(c.config.MQTT.BaseTopic, &deviceConfig, protocol)
	topic := discovery.GenerateDiscoveryTopic(c.config.MQTT.HomeAssistant.DiscoveryPrefix, address)

	if err := c.mqttClient.Publish(topic, payload, 1, true); err != nil {
		c.logger.Warn("Failed to publish discovery for device", "address", address, "error", err)
		return
	}

	c.logger.Debug("Published discovery for device", "address", address, "topic", topic)
}

// handleHAStatus handles Home Assistant status messages.
func (c *Controller) handleHAStatus(_ string, payload []byte) {
	c.logger.Debug("Home Assistant status received", "payload", string(payload))
	c.publishDiscovery()
}

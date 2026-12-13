// Package controller manages the application lifecycle and coordinates all components.
package controller

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/markis/ha-mqtt/bridge"
	"github.com/markis/ha-mqtt/healthcheck"
	"github.com/markis/ha-mqtt/runner"

	"csible2mqtt/internal/ble"
	"csible2mqtt/internal/config"
	"csible2mqtt/internal/decoder"
	"csible2mqtt/internal/discovery"
	"csible2mqtt/pkg/version"
)

// Static errors.
var (
	ErrDeviceNotFound = errors.New("device not found in configuration")
	ErrRunner         = errors.New("failed to create runner")
)

// Controller manages the application lifecycle and coordinates all components.
type Controller struct {
	config      *config.Config
	bridge      *bridge.Bridge
	decoder     *decoder.Decoder
	healthCheck *healthcheck.File

	// Protocol tracking: discovery is only published once the device's
	// generation is known, and later republishes reuse it.
	protocolMu     sync.RWMutex
	knownProtocols map[string]string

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
		config:         cfg,
		knownProtocols: make(map[string]string),
		healthCheck:    healthcheck.New(os.Getenv("HEALTHCHECK_FILE"), logger),
		logger:         logger,
	}

	// Setup the MQTT bridge (last will, availability, discovery publishing).
	controller.bridge, err = bridge.New(bridge.Options{
		MQTT:             cfg.MQTT,
		ClientID:         fmt.Sprintf("csible2mqtt-%d", time.Now().Unix()),
		HealthCheck:      controller.healthCheck,
		Logger:           logger,
		RefreshDiscovery: controller.publishDiscovery,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create MQTT bridge: %w", err)
	}

	// Setup decoder (BLE protocol and per-device supervision)
	controller.decoder = decoder.NewDecoder(cfg, source, logger)

	return controller, nil
}

// Run starts the application and blocks until a signal arrives.
func (c *Controller) Run() error {
	app, err := runner.New(runner.Options[*decoder.Message]{
		Name:          "csible2mqtt",
		Version:       version.Version,
		Logger:        c.logger,
		Source:        c.decoder,
		HandleMessage: c.handleMessage,
		OnStart:       c.bridge.Start,
		OnShutdown:    c.shutdown,
		// Sleep mode only applies when configured and every device reported.
		ShouldSleep: c.decoder.AllDevicesReported,
		SleepFor:    time.Duration(c.config.General.SleepFor) * time.Second,
		OnSleep:     c.decoder.ResetReportedStatus,
		HealthCheck: c.healthCheck,
	})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRunner, err)
	}

	if err := app.RunWithSignals(); err != nil {
		return fmt.Errorf("failed to run application: %w", err)
	}

	return nil
}

// shutdown stops publishing and closes the broker connection.
func (c *Controller) shutdown() {
	c.logger.Info("Shutting down csible2mqtt...")
	c.bridge.Stop()
	c.logger.Info("Shutdown complete")
}

// handleMessage processes an incoming device state update.
func (c *Controller) handleMessage(msg *decoder.Message) error {
	if msg == nil {
		return nil
	}

	deviceName := msg.DeviceID
	if msg.Config != nil {
		deviceName = msg.Config.Name
	}
	c.logger.Info("Received device update", "device", deviceName, "address", msg.DeviceID)

	return c.processMessage(msg)
}

// processMessage processes a single device state update from the decoder.
func (c *Controller) processMessage(msg *decoder.Message) error {
	if msg.Config == nil {
		return fmt.Errorf("%w: %s", ErrDeviceNotFound, msg.DeviceID)
	}

	// State and attributes are published retained, so Home Assistant sees the
	// last known values after a restart.
	if err := c.bridge.PublishStateValues(msg.DeviceID, msg.State, time.Now()); err != nil {
		return fmt.Errorf("failed to publish state: %w", err)
	}

	if err := c.bridge.PublishAttributes(msg.DeviceID, msg.Attributes); err != nil {
		return fmt.Errorf("failed to publish attributes: %w", err)
	}

	// Publish discovery for the resolved address with the device's actual
	// protocol. This is idempotent (retained, overwritten) and covers devices
	// configured without an explicit address.
	c.rememberDeviceProtocol(msg.DeviceID, msg.Protocol)
	c.publishDeviceDiscovery(msg.DeviceID, msg.Protocol, msg.Config)

	return nil
}

// publishDiscovery publishes Home Assistant discovery messages for all
// configured devices whose protocol is known. Publishing before the protocol
// is known would announce the wrong entity set: Home Assistant keeps every
// discovered entity in its registry, so a speculative payload leaves
// permanently unknown entities behind. The first state update publishes
// discovery for the device with the correct set.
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

	if err := c.bridge.PublishDiscovery(address, payload); err != nil {
		c.logger.Warn("Failed to publish discovery for device", "address", address, "error", err)
	}
}

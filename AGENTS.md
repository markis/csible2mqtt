# AGENTS.md - Developer Guide for AI Coding Assistants

This guide provides essential information for AI coding assistants working on the csible2mqtt project.

## Project Overview

Chandler Systems BLE to MQTT bridge for water treatment devices with Home Assistant integration. Written in Go 1.25+.
Reads water softener/filter data from Chandler Systems, Inc. Signature valves over Bluetooth Low Energy and publishes readings to MQTT.

## Build, Test, and Lint Commands

### Building
```bash
make build                    # Build for current platform
make build-all                # Build for multiple platforms (linux/darwin, amd64/arm64)
go build -o csible2mqtt ./cmd/csible2mqtt  # Direct build
```

### Testing
```bash
make test                     # Run all tests with verbose output
make test-coverage            # Run tests with coverage report (generates coverage.html)
go test ./...                 # Run all tests
go test -v ./internal/config  # Run tests in a specific package
go test -run TestDefaultValues ./internal/config  # Run a single test
```

### Linting and Formatting
```bash
make lint                     # Lint code with strict rules (via golangci-lint)
make lint-fix                 # Lint and auto-fix issues
make fmt                      # Format code (gofumpt + goimports)
make check-all                # Run fmt + lint + test (full quality check)
golangci-lint run             # Direct linting (mise exec -- golangci-lint run uses the pinned version)
```

### Other Commands
```bash
make clean                    # Remove build artifacts and coverage files
make deps                     # Update and download dependencies
make run                      # Run with sample config
make docker                   # Build Docker image
make docker-test              # Run integration tests with docker compose
make install-tools            # Install tools pinned by .config/mise.toml (via mise)
make setup-dev                # Complete development environment setup
```

## Code Style and Conventions

### File Structure
- `cmd/` - Application entry points (main packages)
- `internal/` - Private application code (cannot be imported by other projects)
- `pkg/` - Public library code (can be imported by other projects)
- `integration-tests/` - Integration test configurations
- `scripts/` - Build and deployment scripts
- `addon/` - Home Assistant add-on packaging

### Import Organization
```go
import (
    // Standard library imports first
    "context"
    "errors"
    "fmt"

    // Third-party imports second
    "github.com/markis/ha-mqtt/bridge"
    "gopkg.in/yaml.v3"

    // Local imports last (prefixed with module name)
    "csible2mqtt/internal/config"
    "csible2mqtt/pkg/version"
)
```

### Indentation and Formatting
- **Go files**: Use tabs (width 4) - enforced by `gofumpt` and `goimports`
- **YAML/JSON**: 2 spaces
- **Makefiles**: Tabs (width 4)
- **Shell scripts**: 2 spaces
- **Markdown**: 2 spaces
- Line length: 140 characters maximum
- Always insert final newline, trim trailing whitespace
- Use UTF-8 encoding, LF line endings

### Naming Conventions
- **Packages**: lowercase, single word when possible (e.g., `config`, `mqtt`, `decoder`)
- **Types**: PascalCase (e.g., `Config`, `DeviceConfig`, `ClientConfig`)
- **Functions/Methods**: PascalCase for exported, camelCase for unexported
- **Variables**: camelCase for local, PascalCase for exported constants
- **Acronyms**: Preserve case in names (e.g., `MQTT`, `BLE`, `GATT`, `TLS`)

### Error Handling
```go
// Define static errors at package level for better error handling
var (
    ErrConfigNotFound      = errors.New("configuration file not found")
    ErrNoDevicesConfigured = errors.New("at least one device must be configured")
    ErrInvalidAuthToken    = errors.New("invalid auth token")
)

// Wrap errors with context using fmt.Errorf and %w
func LoadConfig(path string) (*Config, error) {
    data, err := os.ReadFile(path)
    if err != nil {
        return nil, fmt.Errorf("failed to load configuration file %s: %w", path, err)
    }
    // ...
}

// Use errors.Join for combining multiple errors

// Always check and handle errors explicitly
```

### Logging
```go
// Use structured logging with log/slog
logger.Info("Starting application", "version", version.Version)
logger.Debug("Configuration loaded", "devices", len(cfg.Devices), "mqtt_host", cfg.MQTT.Host)
logger.Error("Failed to connect", "error", err)

// Pass logger through constructors, default to slog.Default()
```

### Testing
- Test files: `*_test.go` in same package
- Use table-driven tests for multiple test cases
- Test function naming: `TestFunctionName` or `TestType_Method`
- Define test constants at package level for reusability
- Use `t.Errorf()` for non-fatal errors, `t.Fatalf()` for fatal errors
- Hardware access goes through interfaces (`ble.DeviceSource`, `ble.Device`); tests use fakes in `internal/decoder/fakes_test.go`

### Comments and Documentation
- All exported types, functions, and constants must have doc comments
- Doc comments start with the name of the element
- Prefer clarity over brevity in comments

### Security Considerations
- Clean file paths to prevent directory traversal: `filepath.Clean(path)`
- Validate all user inputs before processing
- Don't log sensitive information (passwords, tokens)

## Architecture

Two Chandler Systems device protocols are supported, selected by the GATT profile the device exposes after connecting:

- **Legacy View** (`internal/decoder/legacyview.go`, `legacy_session.go`): Legacy View valves (CS_Meter_Soft, EVB019/EVB034) over the Nordic UART Service. Hello (20x 0x74) → seed challenge → PIN login (fixed header + bitwise-rotation-obfuscated seed XORed with PIN digits) → get-data (20x 0x75) → dashboard/advanced/history packets. One poll per connection; the valve stops accepting writes when idle, so each poll cycle reconnects. Ported from the pycsmeter reference client.
- **Signature** (`internal/decoder/session.go`, `transport.go`, `queue.go`, `state.go`): Signature valves (C2_ prefix) over the custom CSI GATT service. Packet framing (header bits, CRC-16 CCITT-FALSE variant, seed 0xFFFF, little-endian on the wire), TX queue (1500 ms ACK timeout, 3000 ms response timeout, 4 retries), framed JSON stream, 17-byte API token auth, 30 s handshake / 10 s silence watchdogs. Mirrors Chandler Systems' reference implementation ([ChandlerSystems/csi-ble-ha-bridge](https://github.com/ChandlerSystems/csi-ble-ha-bridge)) and the official [Signature-API-Guide](https://github.com/ChandlerSystems/Signature-API-Guide).

The hardware (BLE) layer is isolated behind interfaces so tests never need a Bluetooth adapter:

- `internal/ble` - BLE hardware access (scan, connect, GATT profile resolution: CSI or NUS). Wraps `tinygo.org/x/bluetooth` (BlueZ over D-Bus on Linux; pure Go, no CGO).
- `internal/decoder` - Both device protocols and the per-device supervision with reconnect backoff. Protocol selection by GATT profile (`Profile() == "NUS"` → Legacy View, else Signature). Inject `ble.DeviceSource` fakes in tests.
- `internal/mqtt` - Removed: the MQTT client now comes from `github.com/markis/ha-mqtt/mqtt`.
- `internal/discovery` - Device entity tables (Signature and Legacy View) plus the payload assembly that feeds `ha-mqtt`'s discovery Builder; one HA device per BLE device.
- `internal/controller` - Wires the BLE decoder to `ha-mqtt`'s `bridge` (availability, discovery refresh, retained publishing) and `runner` (restart, sleep mode, health check, signal handling).
- `internal/config` - Application-specific settings (BLE, devices) around the shared MQTT/TLS/Home Assistant config from `github.com/markis/ha-mqtt/config`, plus validation.
- `cmd/csibledump` - Diagnostic tool: `-scan`, `-scan-all`, `-gatt`, `-sniff`, and the full decoder pipeline printing decoded JSON (no MQTT). Use it for live hardware testing.

The MQTT and Home Assistant plumbing (`mqtt`, `discovery` payload types and topics, `config` MQTT settings, the availability/discovery lifecycle, the health-check heartbeat and the supervision loop) lives in the shared [ha-mqtt](https://github.com/markis/ha-mqtt) library. Change it there rather than duplicating it here.

## Protocol Constants

Legacy View: hello = 20x 0x74; get-data = 20x 0x75; login header `74 74 50 41 53 0D 99` + obfuscated PIN; response packets start `74 74 00` (hello), `75 75 00` (dashboard), `75 75 01` (advanced), `75 75 02` (history, 4 chunks, 62 days x 10 gal); fields big-endian; battery = ADC x 0.08797; BCD version/serial. The valve drops writes after ~30 s idle — one poll per connection.

Signature: header bits First=0x80, Last=0x40, KeepAlive=0x20, KeepAliveType=0x10, AckNak=0x08, AckNakType=0x04, Timeout=0x02, TimeoutType=0x01. Key frames: ID=0xEA, ACK=0xCC, NAK=0xC8, Marco=0xE0, Polo=0xF0, TimeoutQuery=0xC2, TimeoutAck=0xC3, disconnect='R'.

GATT profiles: Chandler Systems devices expose one of two services — the custom CSI service `a725458c-bee1-4d2e-9555-edf5a8082303` (notify `...bee2-...`, write `...bee3-...`, used by Signature valves) or the Nordic UART Service `6e400001-b5a3-f393-e0a9-e50e24dcca9e` (notify TX `...0003-...`, write RX `...0002-...`, used by Legacy View valves like CS_Meter_Soft). The profile selects the protocol. Devices advertise manufacturer ID `0x073A`; the local name varies by product line (`C2_...`, `CS_...`) and is informational. Address matching is case-insensitive because macOS CoreBluetooth exposes opaque UUID addresses instead of MACs.

## Linting Configuration

This project uses **golangci-lint** with 80+ strict linters enabled (see `.golangci.yml`). Key linters:
- Core: `errcheck`, `govet`, `ineffassign`, `staticcheck`, `unused`
- Error handling: `err113`, `errorlint`, `wrapcheck`, `nilerr`, `nilnil`
- Security: `gosec`
- Style: `revive`, `gocritic`, `gofumpt`, `goimports`, `tagalign`
- Complexity: `gocyclo` (max 15), `nestif` (max 5), `exhaustive`
- Performance: `prealloc`, `perfsprint`

Test files have relaxed rules for: `dupl`, `errcheck`, `forcetypeassert`, `gosec`, `noctx`, `wrapcheck`

Always run `make lint` or `make check-all` before committing code.

## Git Workflow

- Main branch: `main`
- Create feature branches from `main`
- Commit messages should be clear and descriptive
- All CI checks must pass before merging

## Dependencies

Key dependencies:
- `github.com/markis/ha-mqtt` - Shared MQTT transport, Home Assistant discovery, config, bridge and supervision
- `tinygo.org/x/bluetooth` - BLE stack (BlueZ via D-Bus on Linux; needs bluetoothd running)
- `gopkg.in/yaml.v3` - YAML parsing
- `github.com/creasty/defaults` - Struct field defaults

## When Making Changes

1. Run tests after changes: `make test`
2. Ensure linting passes: `make lint`
3. For config changes, update both JSON and YAML parsing (and `addon/config.yaml` schema)
4. For MQTT changes, test Home Assistant discovery integration
5. For protocol changes, cross-check against the reference implementation (github.com/ChandlerSystems/csi-ble-ha-bridge) and add decoder tests
6. Update README.md if user-facing features change
7. Consider backward compatibility for configuration files

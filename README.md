# csible2mqtt

Chandler Systems BLE to MQTT bridge for water treatment devices with Home Assistant integration.

Reads water softener and filter data from [Chandler Systems, Inc.](https://chandlersystemsinc.com) valves using Bluetooth Low Energy and publishes readings to MQTT with automatic Home Assistant discovery.

## Supported Devices

Two Chandler Systems device generations are supported, selected automatically by the GATT profile the device exposes:

- **Legacy View valves** (e.g. `CS_Meter_Soft`, EVB019/EVB034 hardware) — Nordic UART Service, request/response packets, PIN login (the valve's `btPP` menu code, default `1234`). One poll per connection.
- **Signature valves** (`C2_` name prefix) — custom CSI GATT profile, framed JSON stream with a 17-byte API token.

Both are identified over Bluetooth manufacturer ID `0x073A`.

## Quick Start

### Docker

```bash
docker run -d \
  --name csible2mqtt \
  --network host \
  -v /var/run/dbus:/var/run/dbus \
  -v /path/to/config.yaml:/etc/csible2mqtt.yaml \
  ghcr.io/markis/csible2mqtt:latest
```

> The container talks to the host's BlueZ daemon over D-Bus, so `--network host`
> and the system bus directory are required. Mount `/var/run/dbus` (the
> directory, not the socket file — file bind-mounts fail when the image lacks
> the destination parent). The Bluetooth adapter must be powered and not
> blocked (`bluetoothctl power on`, `rfkill unblock bluetooth`).
> On Raspberry Pi OS / DietPi, make sure Bluetooth is not disabled
> (`dtoverlay=disable-bt` absent from /boot/config.txt, BlueZ installed).
> The image runs as a non-root user; because the system D-Bus daemon refuses
> connections from UIDs without a host passwd entry, run with a UID that
> exists on the host — for example `--user 1000:1000` — or add the
> distroless user (uid 65532) to the host.

### Docker Compose

```yaml
services:
  csible2mqtt:
    image: ghcr.io/markis/csible2mqtt:latest
    network_mode: host
    volumes:
      - /var/run/dbus:/var/run/dbus
      - ./config.yaml:/etc/csible2mqtt.yaml
    restart: unless-stopped
```

## Configuration

Configuration can be provided via YAML or JSON. The application searches for config files in this order:

1. `/data/options.json` (Home Assistant add-on)
2. `/data/options.yaml`
3. `/data/options.yml`
4. `/etc/csible2mqtt.yaml`
5. Path specified by `-config` flag

### Example Configuration

```yaml
general:
  sleep_for: 0              # Seconds to sleep after all devices report (0 = continuous)
  verbosity: info           # debug, info, warning, error, none
  health_check_enabled: true

ble:
  adapter: ""               # Bluetooth adapter (e.g. hci0), empty for default
  scan_timeout_seconds: 30  # Timeout per scan attempt
  connect_timeout_seconds: 30
  device_retry_seconds: 5   # Reconnect backoff cap
  packet_size: 128          # Max payload bytes per BLE packet chunk

mqtt:
  host: localhost
  port: 1883
  user: ""
  password: ""
  base_topic: csi
  tls:
    enabled: false
    insecure: false
    ca: ""
    cert: ""
    keyfile: ""
  homeassistant:
    enabled: true
    discovery_prefix: homeassistant
    status_topic: homeassistant/status

devices:
  - address: "AA:BB:CC:DD:EE:FF"
    name: "Water Softener"
    # Legacy View valves: the btPP PIN from the valve menu (default 1234)
    password: "1234"
    # How often to poll the valve, in seconds
    poll_seconds: 60

  # Signature valves use auth_token instead of password:
  # - address: "AA:BB:CC:DD:EE:FF"
  #   name: "Signature Valve"
  #   auth_token: "0123456789ABCDEF0123456789ABCDEF01"
```

### Device Configuration Options

| Option | Description | Default |
|--------|-------------|---------|
| `address` | Device MAC address (required when multiple devices are configured) | first discovered device |
| `name` | Display name | `Water Softener` |
| `password` | Legacy View valve PIN (the `btPP` menu code) | `1234` |
| `poll_seconds` | Legacy View poll interval | `60` |
| `auth_token` | Signature valve 34 hex character (17 byte) API token | (required for Signature) |
| `icon` | [Icon for Home Assistant](https://pictogrammers.com/library/mdi/) (main water sensor) | `mdi:water` |
| `expire_after` | Seconds until entities become unavailable | 0 (disabled) |
| `force_update` | Publish state even when unchanged | `false` |

## Home Assistant Entities

Each configured device gets a Home Assistant device with the entity set matching its protocol.

### Legacy View valves

| Entity | Description |
|--------|-------------|
| `time` | Device clock |
| `battery_voltage` | Backup battery voltage |
| `current_flow` | Current flow (gal/min) |
| `soft_water_remaining` | Soft water capacity remaining (gal) |
| `treated_usage_today` | Treated water used today (gal) |
| `peak_flow_today` | Peak flow today (gal/min) |
| `water_hardness` | Hardness setting (gpg) |
| `regen_time` | Scheduled regeneration time |
| `regen_days` / `days_to_regen` | Regeneration schedule |
| `water_used_yesterday` | Yesterday's usage (gal) |
| `firmware_version` | Valve firmware |
| `signal_strength` | BLE signal strength from the last connection (dBm) |
| `last_seen` | Last update timestamp |

The full decoded state (serial number, 62-day water usage history, raw ADC) is published on the device's attributes topic.

### Signature valves

| Entity | Description |
|--------|-------------|
| `time` | Device clock (HH:MM:SS) |
| `regen_active` | Whether a regeneration is running |
| `regen_step` | Current regeneration step (Backwash, Brine Draw, ...) |
| `device_type` | Metered Softener, Backwashing Filter, ... |
| `firmware_version` | Valve firmware version |
| `present_flow` | Current flow (gal/min) |
| `salt_remaining` | Salt remaining (lb) |
| `aeration_days` | Aeration days |
| `battery_voltage` / `battery_percent` | Backup battery |
| `total_gallons` / `total_gallons_remaining` | Gallon counters |
| `water_used_today` / `avg_water_used` / `peak_flow_today` | Usage statistics |
| `water_hardness` | Hardness setting (gpg) |
| `days_until_regen` / `days_since_last_regen` / `gallons_since_last_regen` | Regen scheduling |
| `regen_counter` | Regen count |
| `valve_error` | Valve error state |
| `signal_strength` | BLE signal strength from the last connection (dBm) |
| `last_seen` | Last update timestamp |

The full decoded device state (dealer info, cycle settings, counters, MTU, error logs count, and more) is published on the device's attributes topic.

## Reliability Behavior

The application self-recovers from connection drops instead of waiting for the container health check to restart it:

- **Per-device reconnect.** Each device has its own supervisor: scan, connect, authenticate, stream. If a session dies (link silence for 10 s, handshake timeout of 30 s, write failure), the supervisor reconnects with exponential backoff (500 ms doubling, capped at `ble.device_retry_seconds`).
- **Continuous scanning.** One shared scan runs for the lifetime of the app; devices that come back into range are picked up immediately. If the scan ends unexpectedly (bluetoothd restart), it restarts automatically.
- **MQTT publishes are bounded.** Publishes, subscribes, and unsubscribes time out after 10 seconds. During a broker outage, readings still log and the health check heartbeat stays fresh; failed publishes are retried on the next reading.
- **Health check file.** `HEALTHCHECK_FILE` is touched on each device update and once per successful device (re-)acquisition. The container health check (`csible2mqtt -healthcheck`) fails when the file is older than 5 minutes. This is the last-resort backstop: it only trips if self-recovery has already failed.

## Protocol

csible2mqtt implements two Chandler Systems device protocols in Go, selected by the GATT profile the device exposes:

### Legacy View valves (Nordic UART Service)

- Connect to the NUS service (`6e400001-...`), subscribe to notifications on the TX characteristic (`...0002-...` is the write/RX side)
- Hello: write twenty `0x74` bytes; the valve responds with its BCD firmware version, serial, a seed byte, and the authenticated flag
- Login: a fixed header (`74 74 50 41 53 0D 99`) plus the seed obfuscated through a bitwise rotation cipher XORed with the PIN digits; the valve answers with an authenticated hello
- Get data: write twenty `0x75` bytes; the valve responds with a dashboard packet (time, battery ADC, flow, soft water remaining, usage, hardness, regen time), an advanced packet (regen days), and four history chunks (62 days of usage, tens of gallons each)
- One poll per connection: the valve stops accepting writes after an idle period, matching the reference client's connect-read-disconnect pattern

### Signature valves (custom CSI service)

- Active scan; devices identified by Bluetooth manufacturer ID `0x073A` (Chandler Systems, Inc.). The advertised local name varies by product line (`C2_...` for Signature valves, `CS_...` for Legacy View valves) and is informational only.
- GATT service `a725458c-bee1-4d2e-9555-edf5a8082303` with a notify characteristic (`...bee2-...`) and a write characteristic (`...bee3-...`)
- Packet framing: `[header byte][payload][CRC-16 LE]` with first/last chunk markers and multi-chunk reassembly
- Handshake: raw `0xEA` ID packet, then the raw ACK byte `0xCC` followed by the 17-byte API token
- Keep-alives: Marco (`0xE0`) answered with Polo (`0xF0`); timeout queries (`0xC2`) answered with `0xC3`
- Every accepted data chunk is acknowledged (`0xCC`); CRC failures are NAKed (`0xC8`)
- Payloads are UTF-8 JSON objects; values are applied to a valve state model with the device's fixed-point scaling

## Limitations

- Read-only: the write commands the protocols support (trigger regen, set time, ...) are not yet exposed over MQTT.
- RSSI is the signal strength from the advertisement that led to each connection, refreshed every poll cycle; there is no continuous per-notification RSSI while connected.
- Device credentials are per-device (PIN or API token); there is no pairing or bonding (the protocols' only security is the app-level credential).

## Development

A diagnostic tool, `csibledump`, exercises the full BLE stack without MQTT:

```bash
make build && go build -o csibledump ./cmd/csibledump
./csibledump -scan                 # scan for CSI advertisements
./csibledump -gatt                  # dump a device's GATT table
./csibledump -sniff                 # connect and dump raw notification frames
./csibledump -password 1234         # full pipeline: connect, login, decoded JSON state
```

```bash
# Setup development environment
make setup-dev

# Build
make build

# Run tests
make test

# Lint
make lint

# See all available targets
make
```

## Acknowledgments

Special thanks to these projects that made this possible:

- [csi-ble-ha-bridge](https://github.com/ChandlerSystems/csi-ble-ha-bridge) - Chandler Systems' reference ESP32 implementation of the Signature BLE protocol
- [Signature-API-Guide](https://github.com/ChandlerSystems/Signature-API-Guide) - Chandler Systems' official Signature Bluetooth API documentation
- [pycsmeter](https://github.com/ptorsten/pycsmeter) - Reference Python client for Legacy View valves; the Legacy View protocol implementation is ported from it
- [rtlsdr2mqtt](https://github.com/markis/rtlsdr2mqtt) - Project structure, MQTT, and Home Assistant discovery scaffolding
- [tinygo.org/x/bluetooth](https://github.com/tinygo-org/bluetooth) - Cross-platform BLE stack

## License

AGPL-3.0

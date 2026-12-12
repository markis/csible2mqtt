# CSI BLE to MQTT

Read Chandler Systems, Inc. water treatment devices (Signature valves) via Bluetooth Low Energy and publish their state to MQTT with Home Assistant auto-discovery.

## Requirements

- Bluetooth adapter (the host runs BlueZ; Home Assistant OS ships it)
- MQTT broker (the Home Assistant Mosquitto add-on works great)
- A Chandler Systems device API token (34 hex characters)

## Supported Devices

Any Chandler Systems, Inc. BLE device advertising with manufacturer ID `0x073A` and the `C2_` name prefix, including:

- Metered and timeclock softeners (Signature)
- Backwashing filters (including HydroxR and ReactR)
- Ultra filters
- Aeration filters

## Configuration

### General Settings

| Option | Description | Default |
|--------|-------------|---------|
| `sleep_for` | Seconds to sleep after all devices report (0 = continuous) | `0` |
| `verbosity` | Log level (debug, info, warning, error, none) | `info` |
| `health_check_enabled` | Enable the health check heartbeat | `true` |

### BLE Settings

| Option | Description | Default |
|--------|-------------|---------|
| `adapter` | Bluetooth adapter to use (empty for default) | `` |
| `scan_timeout_seconds` | Timeout per scan attempt | `30` |
| `connect_timeout_seconds` | Timeout per connection attempt | `30` |
| `device_retry_seconds` | Reconnect backoff cap | `5` |
| `packet_size` | Maximum payload bytes per BLE packet chunk | `128` |

### MQTT Settings

| Option | Description | Default |
|--------|-------------|---------|
| `host` | MQTT broker host (empty to use the Supervisor) | `` |
| `port` | MQTT broker port | `1883` |
| `user` | MQTT username | `` |
| `password` | MQTT password | `` |
| `base_topic` | MQTT base topic | `csi` |
| `tls.enabled` | Enable TLS | `false` |
| `tls.insecure` | Skip TLS certificate verification | `false` |
| `homeassistant.enabled` | Publish Home Assistant discovery | `true` |

### Devices

| Option | Description | Default |
|--------|-------------|---------|
| `address` | Device MAC address (required with multiple devices) | `` |
| `name` | Display name | `Water Softener` |
| `password` | Legacy View valve PIN (the `btPP` menu code) | `1234` |
| `poll_seconds` | Legacy View poll interval | `60` |
| `auth_token` | Signature valve 34 hex character API token | `` |
| `icon` | Home Assistant icon for the main water sensor | `mdi:water` |
| `expire_after` | Seconds until entities become unavailable (0 disables) | `0` |
| `force_update` | Publish updates even when unchanged | `false` |

### Example

```yaml
devices:
  - address: "AA:BB:CC:DD:EE:FF"
    name: "Water Softener"
    password: "1234"
```

## Home Assistant Entities

**Legacy View valves** (e.g. CS_Meter_Soft) publish: time, battery voltage, current flow, soft water remaining, treated usage today, peak flow today, water hardness, regen time, regen days, days to regen, water used yesterday, firmware version, last seen.

**Signature valves** publish: time, regenerating, regen step, device type, firmware version, present flow, salt remaining, aeration days, battery, total gallons, water usage statistics, water hardness, regen scheduling, regen counter, valve error, last seen.

## Getting Device Credentials

- **Legacy View valves**: the Bluetooth PIN is shown on the valve's display menu as `btPP` (default `1234`).
- **Signature valves**: the device API token is provided by Chandler Systems, Inc. for your valve (17 bytes as 34 hex characters). Contact your dealer or see the Chandler Systems Signature API guide.

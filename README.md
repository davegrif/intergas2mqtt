# intergas2mqtt – Intergas LAN2RF → MQTT Bridge

This program polls data from an **Intergas InComfort / LAN2RF gateway**, converts it into structured MQTT topics, and optionally publishes **Home Assistant autodiscovery entities** for easy integration.

Supports:
- Multiple heaters (up to 8)
- Up to 2 thermostats per heater
- Full **fault code mapping** (E0–E30)
- **BasicAuth** for protected gateways (`/protect/` path)
- **Home Assistant autodiscovery** (climate + sensor + binary_sensor)
- **English** topic and entity naming
- **Robust HTTP + MQTT reconnect behavior**

---

## ⚙️ Example configuration (`/etc/intergas2mqtt.yaml`)

```yaml
lan2rf:
  host: 192.168.100.101
  user: ""
  password: ""
  poll_interval: 5

mqtt:
  host: mqtt-broker.local
  port: 1883
  user: mqttuser
  password: mqttpass
  base_topic: intergas
  client_id: intergas2mqtt

home_assistant:
  autodiscovery: true
  discovery_prefix: homeassistant

logging:
  stdout: true
  file: /var/log/intergas2mqtt.log
```

---

## 🏷️ MQTT Topics Overview

| Topic | Description | Example Payload |
|--------|--------------|----------------|
| `intergas/<serial>/state` | Boiler (heater) state | `{ "flow_temp": 63.4, "system_pressure": 1.6, "burner_active": true }` |
| `intergas/<serial>/availability` | Online/offline heartbeat | `"online"` / `"offline"` |
| `intergas/<serial>/t1/state` | Thermostat 1 state | `{ "room_temp": 20.5, "setpoint": 21.0, "override_temp": 0 }` |
| `intergas/<serial>/t1/set/setpoint` | Set new setpoint (°C) | `21.5` |
| `intergas/<serial>/t2/state` | Thermostat 2 state | same structure as above |
| `intergas/<serial>/t2/set/setpoint` | Setpoint command for thermostat 2 | `18.0` |

---

## 🧩 MQTT Payload (boiler-level)

```json
{
  "nodenr": 140,
  "rfstatus_cntr": 133,
  "flow_temp": 63.44,
  "dhw_temp": 49.11,
  "system_pressure": 1.58,
  "display_code": 126,
  "status_text": "standby",
  "rssi": -71,
  "pump_active": false,
  "burner_active": false,
  "dhw_active": false,
  "fault_active": false,
  "timestamp": 1735077000
}
```

---

## 🧠 Fault & Display Mapping

| Type | Example | Description |
|-------|----------|-------------|
| **Display codes** | `102 → "central heating"` | Normal operating states |
| **Fault codes** | `4 → "no flame signal (E4)"` | Error/lockout states |
| Both are automatically decoded into English text in `status_text`.

---

## 🏠 Home Assistant Autodiscovery

If `autodiscovery: true` and `discovery_prefix: homeassistant` are set, the bridge automatically registers:
- **1 climate entity per thermostat** (`climate.intergas_<serial>_t1`)
- **sensors** for temperatures, pressure, and RF strength
- **binary_sensors** for pump, burner, DHW, and fault

Example entity names in Home Assistant:

| Entity | Description |
|---------|--------------|
| `sensor.intergas_<serial>_flow_temp` | CH flow temperature |
| `sensor.intergas_<serial>_dhw_temp` | Hot water temperature |
| `sensor.intergas_<serial>_system_pressure` | Boiler pressure |
| `binary_sensor.intergas_<serial>_burner_active` | True while burner is on |
| `climate.intergas_<serial>_t1` | Thermostat 1 control |

---

## 🪵 Logging

Startup log example:
```
2025/10/25 10:00:00 intergas2mqtt v1.3.0 started at 2025-10-25T10:00:00+02:00 – gateway=192.168.100.101
2025/10/25 10:00:01 [HRE_123456] start polling (heater=0, interval=5s)
2025/10/25 10:00:02 [HRE_123456] Setpoint updated to 21.0°C
2025/10/25 10:00:03 [HRE_123456] unknown code 253 (unknown display code (253))
```

---

## 🧱 Build & Run

**Build binary:**
```bash
go build -o intergas2mqtt intergas2mqtt.go
```

**Run:**
```bash
./intergas2mqtt /etc/intergas2mqtt.yaml
```

or as a systemd service:
```
[Unit]
Description=Intergas LAN2RF to MQTT bridge
After=network-online.target

[Service]
ExecStart=/usr/local/bin/intergas2mqtt /etc/intergas2mqtt.yaml
Restart=always

[Install]
WantedBy=multi-user.target
```

---

## 🌍 Internationalization Notes

- All logs, MQTT keys, and Home Assistant entities are in **English**.
- Fault codes follow official Intergas documentation (E0–E30).
- Fully compatible with UK Intergas models (ECO RF, HRE, Xtreme, Xclusive).

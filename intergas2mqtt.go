// File: intergas2mqtt.go
package main

import (
	"encoding/json"
	"fmt"
	"gopkg.in/yaml.v3"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

const version = "v1.3.0"

// -----------------------------
// Config
// -----------------------------

type Config struct {
	Lan2rf struct {
		Host          string  `yaml:"host"`
		User          string  `yaml:"user,omitempty"`
		Password      string  `yaml:"password,omitempty"`
		PollInterval  int     `yaml:"poll_interval"`
		DefaultThermo int     `yaml:"default_thermostat"` // kept for backwards-compat
		Thermostats   *[8]int `yaml:"thermostats,omitempty"`
	} `yaml:"lan2rf"`
	Mqtt struct {
		Host      string `yaml:"host"`
		Port      int    `yaml:"port"`
		User      string `yaml:"user"`
		Password  string `yaml:"password"`
		BaseTopic string `yaml:"base_topic"`
		ClientID  string `yaml:"client_id"`
	} `yaml:"mqtt"`
	HomeAssistant struct {
		Autodiscovery   bool   `yaml:"autodiscovery"`
		DiscoveryPrefix string `yaml:"discovery_prefix"`
	} `yaml:"home_assistant"`
	Logging struct {
		Stdout bool   `yaml:"stdout"`
		File   string `yaml:"file"`
	} `yaml:"logging"`
}

// -----------------------------
// Gateway JSON structures
// -----------------------------

type HeaterList struct {
	Heaterlist [8]*string `json:"heaterlist"`
}

type Data struct {
	Nodenr int `json:"nodenr"`

	ChTempLsb  int `json:"ch_temp_lsb"`
	ChTempMsb  int `json:"ch_temp_msb"`
	TapTempLsb int `json:"tap_temp_lsb"`
	TapTempMsb int `json:"tap_temp_msb"`
	ChPressLsb int `json:"ch_pressure_lsb"`
	ChPressMsb int `json:"ch_pressure_msb"`

	RoomTemp1Lsb int `json:"room_temp_1_lsb"`
	RoomTemp1Msb int `json:"room_temp_1_msb"`
	SetTemp1Lsb  int `json:"room_temp_set_1_lsb"`
	SetTemp1Msb  int `json:"room_temp_set_1_msb"`
	RoomTemp2Lsb int `json:"room_temp_2_lsb"`
	RoomTemp2Msb int `json:"room_temp_2_msb"`
	SetTemp2Lsb  int `json:"room_temp_set_2_lsb"`
	SetTemp2Msb  int `json:"room_temp_set_2_msb"`

	OvrSet1Msb int `json:"room_set_ovr_1_msb"`
	OvrSet1Lsb int `json:"room_set_ovr_1_lsb"`
	OvrSet2Msb int `json:"room_set_ovr_2_msb"`
	OvrSet2Lsb int `json:"room_set_ovr_2_lsb"`

	DisplayCode  int `json:"displ_code"`
	Rssi         int `json:"rf_message_rssi"`
	IO           int `json:"IO"`
	RfStatusCntr int `json:"rfstatus_cntr"`

	SerialYear  int `json:"serial_year"`
	SerialMonth int `json:"serial_month"`
	SerialLine  int `json:"serial_line"`
	SerialSn1   int `json:"serial_sn1"`
	SerialSn2   int `json:"serial_sn2"`
	SerialSn3   int `json:"serial_sn3"`
}

type Heater struct {
	Index      int
	Serial     string
	StateTopic string // boiler-level state
	AvailTopic string // boiler-level availability
	// Thermostat topics are formed as: /tN/state and /tN/set/setpoint
}

// -----------------------------
// Helpers
// -----------------------------

func decode(lsb, msb int, scale float64) float64 {
	return (float64(msb)*256 + float64(lsb)) / scale
}

// Some temperature fields use 0x7FFF (327.67) as "invalid/not available".
func decodeTemp(lsb, msb int) (float64, bool) {
	v := (float64(msb)*256 + float64(lsb)) / 100.0
	if v >= 327.6 {
		return 0, false
	}
	return v, true
}

func openLogfile(path string) (*os.File, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
}

func fetchJSON(url string, target any, user, pass string) error {
	client := &http.Client{Timeout: 5 * time.Second}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("gateway returned HTTP %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	return json.Unmarshal(body, target)
}

// -----------------------------
// Display & Fault decoding (English)
// -----------------------------

func decodeFault(code int) string {
	faults := map[int]string{
		0:  "sensor self-check (E0)",
		1:  "CH temperature too high (E1)",
		2:  "S1/S2 sensors swapped (E2)",
		4:  "no flame signal (E4)",
		5:  "weak flame signal (E5)",
		6:  "flame detection fault (E6)",
		8:  "incorrect fan speed (E8)",
		10: "sensor fault S1 (E10)",
		11: "sensor fault S1 (E11)",
		12: "sensor fault S1 (E12)",
		13: "sensor fault S1 (E13)",
		14: "sensor fault S1 (E14)",
		20: "sensor fault S2 (E20)",
		21: "sensor fault S2 (E21)",
		22: "sensor fault S2 (E22)",
		23: "sensor fault S2 (E23)",
		24: "sensor fault S2 (E24)",
		27: "outside sensor short (E27)",
		29: "gas valve relay faulty (E29)",
		30: "gas valve relay faulty (E30)",
	}
	if txt, ok := faults[code]; ok {
		return txt
	}
	return fmt.Sprintf("unknown fault code %d", code)
}

func decodeDisplay(code, io int) string {
	statusCodes := map[int]string{
		0:   "opentherm control",
		15:  "external boiler",
		24:  "frost protection",
		37:  "central heating (RF)",
		51:  "internal hot water",
		85:  "sensor test",
		102: "central heating",
		126: "standby",
		153: "postrun boiler",
		170: "service mode",
		204: "hot water",
		231: "postrun heating",
		240: "internal boiler",
		255: "buffer",
	}
	if (io & 1) != 0 { // failure bit
		return decodeFault(code)
	}
	if desc, ok := statusCodes[code]; ok {
		return desc
	}
	return fmt.Sprintf("unknown display code (%d)", code)
}

// -----------------------------
// Home Assistant Discovery (English)
// -----------------------------

func deviceInfo(serial string) map[string]any {
	return map[string]any{
		"ids":  []string{fmt.Sprintf("intergas_%s", serial)},
		"name": fmt.Sprintf("Intergas %s – LAN2RF Gateway", serial),
		"mf":   "Intergas",
		"mdl":  "LAN2RF",
	}
}

func publishHADiscoveryHeater(client mqtt.Client, cfg *Config, h Heater) {
	if !cfg.HomeAssistant.Autodiscovery {
		return
	}
	dp := cfg.HomeAssistant.DiscoveryPrefix
	dev := deviceInfo(h.Serial)

	// Boiler-level sensors (English)
	sensors := []struct {
		Key, Name, Unit, Tpl string
	}{
		{"flow_temp", "CH flow temperature", "°C", "{{ value_json.flow_temp }}"},
		{"dhw_temp", "Hot water temperature", "°C", "{{ value_json.dhw_temp }}"},
		{"system_pressure", "System pressure", "bar", "{{ value_json.system_pressure }}"},
		{"display_code", "Display code", "", "{{ value_json.display_code }}"},
		{"status_text", "Status text", "", "{{ value_json.status_text }}"},
		{"rssi", "RF signal", "dBm", "{{ value_json.rssi }}"},
		{"rfstatus_cntr", "RF status counter", "", "{{ value_json.rfstatus_cntr }}"},
	}
	for _, s := range sensors {
		cfgTopic := fmt.Sprintf("%s/sensor/%s_%s/config", dp, h.Serial, s.Key)
		payload := map[string]any{
			"name":         fmt.Sprintf("Intergas %s %s", h.Serial, s.Name),
			"uniq_id":      fmt.Sprintf("intergas_%s_%s", h.Serial, s.Key),
			"stat_t":       h.StateTopic,
			"val_tpl":      s.Tpl,
			"unit_of_meas": s.Unit,
			"avty_t":       h.AvailTopic,
			"dev":          dev,
		}
		b, _ := json.Marshal(payload)
		client.Publish(cfgTopic, 1, true, b)
	}

	// Boiler-level binary sensors (English)
	binarySensors := []struct {
		Key, Name, DeviceClass string
	}{
		{"pump_active", "Pump active", "running"},
		{"burner_active", "Burner active", "heat"},
		{"dhw_active", "DHW active", "running"},
		{"fault_active", "Fault active", "problem"},
	}
	for _, bs := range binarySensors {
		cfgTopic := fmt.Sprintf("%s/binary_sensor/%s_%s/config", dp, h.Serial, bs.Key)
		payload := map[string]any{
			"name":        fmt.Sprintf("Intergas %s %s", h.Serial, bs.Name),
			"uniq_id":     fmt.Sprintf("intergas_%s_%s", h.Serial, bs.Key),
			"stat_t":      h.StateTopic,
			"val_tpl":     fmt.Sprintf("{{ 'ON' if value_json.%s else 'OFF' }}", bs.Key),
			"payload_on":  "ON",
			"payload_off": "OFF",
			"dev_cla":     bs.DeviceClass,
			"avty_t":      h.AvailTopic,
			"dev":         dev,
		}
		b, _ := json.Marshal(payload)
		client.Publish(cfgTopic, 1, true, b)
	}
}

func publishHADiscoveryThermostat(client mqtt.Client, cfg *Config, h Heater, thermo int, tStateTopic, tSetTopic string) {
	if !cfg.HomeAssistant.Autodiscovery {
		return
	}
	dp := cfg.HomeAssistant.DiscoveryPrefix
	dev := deviceInfo(h.Serial)

	// Climate entity per thermostat (English)
	climateCfg := map[string]any{
    "name":          fmt.Sprintf("Intergas %s Thermostat %d", h.Serial, thermo),
    "uniq_id":       fmt.Sprintf("intergas_%s_t%d_climate", h.Serial, thermo),

    "temp_cmd_t":    tSetTopic,
    "temp_stat_t":   tStateTopic,
    "temp_stat_tpl": "{{ value_json.setpoint }}",
    "curr_temp_t":   tStateTopic,
    "curr_temp_tpl": "{{ value_json.room_temp }}",

    // HA climate configuration
    "modes":         []string{"heat"},
    "mode":          "heat",      // ← standaard mode
    "mode_stat_t":   "none",      // ← HA gaat het niet lezen
    "mode_cmd_t":    "none",      // ← HA gaat het niet wijzigen

    "min_temp":      5,
    "max_temp":      30,

    // 0.5°C stap
    "precision":     0.5,
    "temp_step":     0.5,

    "avty_t":        h.AvailTopic,
    "dev":           dev,
}

	cfgTopic := fmt.Sprintf("%s/climate/%s_t%d/config", dp, h.Serial, thermo)
	cb, _ := json.Marshal(climateCfg)
	client.Publish(cfgTopic, 1, true, cb)

	// Optional separate sensors per thermostat (English)
	sensors := []struct {
		Key, Name, Unit, Tpl string
	}{
		{"room_temp", "Room temperature", "°C", "{{ value_json.room_temp }}"},
		{"setpoint", "Setpoint", "°C", "{{ value_json.setpoint }}"},
		{"override_temp", "Override temperature", "°C", "{{ value_json.override_temp }}"},
	}
	for _, s := range sensors {
		cfgTopic := fmt.Sprintf("%s/sensor/%s_t%d_%s/config", dp, h.Serial, thermo, s.Key)
		payload := map[string]any{
			"name":         fmt.Sprintf("Intergas %s %s (T%d)", h.Serial, s.Name, thermo),
			"uniq_id":      fmt.Sprintf("intergas_%s_t%d_%s", h.Serial, thermo, s.Key),
			"stat_t":       tStateTopic,
			"val_tpl":      s.Tpl,
			"unit_of_meas": s.Unit,
			"avty_t":       h.AvailTopic,
			"dev":          dev,
		}
		b, _ := json.Marshal(payload)
		client.Publish(cfgTopic, 1, true, b)
	}
}

// -----------------------------
// Main
// -----------------------------

func main() {
	cfgPath := "/etc/intergas2mqtt.yaml"
	if len(os.Args) > 1 {
		cfgPath = os.Args[1]
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		log.Fatalf("Failed to read configuration: %v", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		log.Fatalf("Invalid configuration (YAML): %v", err)
	}

	if cfg.Logging.File != "" {
		f, err := openLogfile(cfg.Logging.File)
		if err != nil {
			log.Fatalf("Could not open logfile: %v", err)
		}
		defer f.Close()
		log.SetOutput(f)
	}

	log.Printf("intergas2mqtt %s started at %s – gateway=%s", version, time.Now().Format(time.RFC3339), cfg.Lan2rf.Host)

	opts := mqtt.NewClientOptions()
	broker := fmt.Sprintf("tcp://%s:%d", cfg.Mqtt.Host, cfg.Mqtt.Port)
	opts.AddBroker(broker)
	opts.SetClientID(cfg.Mqtt.ClientID)
	opts.SetUsername(cfg.Mqtt.User)
	opts.SetPassword(cfg.Mqtt.Password)
	opts.SetOrderMatters(false)
	client := mqtt.NewClient(opts)
	if token := client.Connect(); token.Wait() && token.Error() != nil {
		log.Fatalf("MQTT connection error: %v", token.Error())
	}
	defer client.Disconnect(250)

	var hl HeaterList
	urlHL := fmt.Sprintf("http://%s/heaterlist.json", cfg.Lan2rf.Host)
	if err := fetchJSON(urlHL, &hl, cfg.Lan2rf.User, cfg.Lan2rf.Password); err != nil {
		log.Fatalf("Failed to fetch heaterlist: %v", err)
	}

	// Build heaters
	heaters := []Heater{}
	for idx, sPtr := range hl.Heaterlist {
		if sPtr == nil || *sPtr == "" {
			continue
		}
		serial := *sPtr
		h := Heater{
			Index:      idx,
			Serial:     serial,
			StateTopic: fmt.Sprintf("%s/%s/state", cfg.Mqtt.BaseTopic, serial),
			AvailTopic: fmt.Sprintf("%s/%s/availability", cfg.Mqtt.BaseTopic, serial),
		}
		heaters = append(heaters, h)
	}

	if len(heaters) == 0 {
		log.Fatalf("No active heaters found")
	}

	// Subscribe to all thermostat setpoint commands (t1..t2)
	for _, h := range heaters {
		for t := 1; t <= 2; t++ {
			setTopic := fmt.Sprintf("%s/%s/t%d/set/setpoint", cfg.Mqtt.BaseTopic, h.Serial, t)
			heaterIndex := h.Index
			serial := h.Serial
			thermo := t

			client.Subscribe(setTopic, 0, func(c mqtt.Client, m mqtt.Message) {
				val, err := strconv.ParseFloat(string(m.Payload()), 64)
				if err != nil {
					log.Printf("[%s T%d] Invalid setpoint payload: %v", serial, thermo, err)
					return
				}
				if val < 5 {
					val = 5
				}
				if val > 30 {
					val = 30
				}
				setpoint := int((val - 5.0) * 10.0)
				// NOTE: The LAN2RF API uses zero-based thermostat indices.
				// Thermostat 1 -> thermostat=0, Thermostat 2 -> thermostat=1.
				// Hence we subtract 1 here to map HA thermostat numbering (1-based) to the API.
				url := fmt.Sprintf("http://%s/data.json?heater=%d&thermostat=%d&setpoint=%d",
					cfg.Lan2rf.Host, heaterIndex, thermo-1, setpoint)

				_ = fetchJSON(url, &struct{}{}, cfg.Lan2rf.User, cfg.Lan2rf.Password)
				log.Printf("[%s T%d] Setpoint updated to %.1f°C", serial, thermo, val)
			})
		}

		// Set availability immediately to online
		client.Publish(h.AvailTopic, 1, true, "online")

		// Home Assistant discovery for boiler-level and thermostats
		publishHADiscoveryHeater(client, &cfg, h)
		for t := 1; t <= 2; t++ {
			tState := fmt.Sprintf("%s/%s/t%d/state", cfg.Mqtt.BaseTopic, h.Serial, t)
			tSet := fmt.Sprintf("%s/%s/t%d/set/setpoint", cfg.Mqtt.BaseTopic, h.Serial, t)
			publishHADiscoveryThermostat(client, &cfg, h, t, tState, tSet)
		}
	}

	interval := cfg.Lan2rf.PollInterval
	if interval < 2 {
		interval = 2
	}

	// Polling per heater
	for _, h := range heaters {
		hh := h
		go func() {
			log.Printf("[%s] start polling (heater=%d, interval=%ds)", hh.Serial, hh.Index, interval)
			for {
				var d Data
				url := fmt.Sprintf("http://%s/data.json?heater=%d", cfg.Lan2rf.Host, hh.Index)
				if err := fetchJSON(url, &d, cfg.Lan2rf.User, cfg.Lan2rf.Password); err != nil {
					log.Printf("[%s] data fetch error: %v", hh.Serial, err)
					client.Publish(hh.AvailTopic, 1, true, "offline")
					time.Sleep(time.Duration(interval) * time.Second)
					continue
				}

				// Boiler-level states from IO bitmask
				faultActive := (d.IO & 1) != 0
				pumpActive := (d.IO & 2) != 0
				dhwActive := (d.IO & 4) != 0
				burnerActive := (d.IO & 8) != 0

				flowTemp := decode(d.ChTempLsb, d.ChTempMsb, 100)
				dhwTemp := decode(d.TapTempLsb, d.TapTempMsb, 100)
				systemPressure := decode(d.ChPressLsb, d.ChPressMsb, 100)
				statusText := decodeDisplay(d.DisplayCode, d.IO)

				if strings.HasPrefix(statusText, "unknown") {
					log.Printf("[%s] unknown code %d (%s)", hh.Serial, d.DisplayCode, statusText)
				}

				boilerPayload := map[string]any{
					"nodenr":          d.Nodenr,
					"rfstatus_cntr":   d.RfStatusCntr,
					"flow_temp":       flowTemp,
					"dhw_temp":        dhwTemp,
					"system_pressure": systemPressure,
					"display_code":    d.DisplayCode,
					"status_text":     statusText,
					"rssi":            d.Rssi,
					"pump_active":     pumpActive,
					"burner_active":   burnerActive,
					"dhw_active":      dhwActive,
					"fault_active":    faultActive,
					"timestamp":       time.Now().Unix(),
				}
				hb, _ := json.Marshal(boilerPayload)
				client.Publish(hh.StateTopic, 0, true, hb)
				client.Publish(hh.AvailTopic, 1, true, "online")

				// Thermostat 1
				if rt, ok := decodeTemp(d.RoomTemp1Lsb, d.RoomTemp1Msb); ok {
					sp, _ := decodeTemp(d.SetTemp1Lsb, d.SetTemp1Msb)
					ov, _ := decodeTemp(d.OvrSet1Lsb, d.OvrSet1Msb)
					tPayload := map[string]any{
						"room_temp":     rt,
						"setpoint":      sp,
						"override_temp": ov,
						"timestamp":     time.Now().Unix(),
					}
					tb, _ := json.Marshal(tPayload)
					client.Publish(fmt.Sprintf("%s/%s/t%d/state", cfg.Mqtt.BaseTopic, hh.Serial, 1), 0, true, tb)
				} else {
					// publish nulls so HA doesn't get stuck with stale values
					tPayload := map[string]any{
						"room_temp":     nil,
						"setpoint":      nil,
						"override_temp": nil,
						"timestamp":     time.Now().Unix(),
					}
					tb, _ := json.Marshal(tPayload)
					client.Publish(fmt.Sprintf("%s/%s/t%d/state", cfg.Mqtt.BaseTopic, hh.Serial, 1), 0, true, tb)
				}

				// Thermostat 2
				if rt, ok := decodeTemp(d.RoomTemp2Lsb, d.RoomTemp2Msb); ok {
					sp, _ := decodeTemp(d.SetTemp2Lsb, d.SetTemp2Msb)
					ov, _ := decodeTemp(d.OvrSet2Lsb, d.OvrSet2Msb)
					tPayload := map[string]any{
						"room_temp":     rt,
						"setpoint":      sp,
						"override_temp": ov,
						"timestamp":     time.Now().Unix(),
					}
					tb, _ := json.Marshal(tPayload)
					client.Publish(fmt.Sprintf("%s/%s/t%d/state", cfg.Mqtt.BaseTopic, hh.Serial, 2), 0, true, tb)
				} else {
					tPayload := map[string]any{
						"room_temp":     nil,
						"setpoint":      nil,
						"override_temp": nil,
						"timestamp":     time.Now().Unix(),
					}
					tb, _ := json.Marshal(tPayload)
					client.Publish(fmt.Sprintf("%s/%s/t%d/state", cfg.Mqtt.BaseTopic, hh.Serial, 2), 0, true, tb)
				}

				time.Sleep(time.Duration(interval) * time.Second)
			}
		}()
	}
	select {}
}


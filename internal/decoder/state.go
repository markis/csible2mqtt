package decoder

import (
	"fmt"
	"strings"
)

// valveState holds the decoded state of a connected Signature valve. It
// mirrors the subset of CsSignatureValveState used for entity publishing and
// attributes.
type valveState struct {
	// Auth
	authState      int
	authAPIEnabled bool

	// General
	serialNumberA   uint32
	serialNumberB   uint32
	firmwareVersion uint32
	deviceType      int

	// Device list
	regenMotorInProgress bool
	isTwinValve          bool
	valveSeries          int

	// Dashboard
	hours, minutes, seconds uint8
	amPM                    int
	batteryVoltage          float64
	batteryPercent          int
	totalGallons            uint32
	totalGallonsRemaining   uint32
	peakFlowDaily           float64
	waterHardness           uint32
	dayOverride             uint32
	currentDayOverride      uint32
	waterUsedToday          float64
	avgWaterUsed            float64
	regenTimeHours          uint32
	regenTimeMinutes        uint32
	regenTimeAmPM           int
	regenTimeRemaining      uint32
	regenTimeType           int
	regenCurrentPosition    uint32
	regenInAeration         bool
	regenSoakTimer          uint32
	prefillEnabled          bool
	prefillDuration         uint32
	prefillSoakMode         bool
	brineTankWidth          int
	brineTankIsSetup        bool
	brineTankTotalSalt      uint32
	brineTankRemainingSalt  uint32

	// Settings
	daysUntilRegen     uint32
	regenDayOverride   uint32
	autoReserveMode    int
	reserveCapacity    uint32
	reserveCapacityGal float64
	totalGrains        uint32
	aerationDays       uint32
	chlorinePulses     uint32
	displayOff         int
	numPositions       uint32

	// History
	daysInOperation       uint32
	daysSinceLastRegen    uint32
	gallonsSinceLastRegen float64
	regenCounter          uint32
	regenCounterReset     uint32
	gallonsTotalizer      float64
	gallonsTotalizerReset float64
	errorLogs             []errorLogEntry

	// Dealer information
	dealerName  string
	dealerPhone string
	dealerAddr1 string
	dealerAddr2 string
	dealerEmail string
	dealerWeb   string

	// Global
	bleMtuTx      uint32
	bleMtuRx      uint32
	valveStatus   uint32
	valveError    int
	presentFlow   float64
	regenActive   bool
	regenState    int
	initialPacket bool
	dataFullySent bool

	// Graphs
	peakFlowGraph []float64
	gallonsDaily  []float64
	gallonsRegens []float64
}

// errorLogEntry is a single valve error log record.
type errorLogEntry struct {
	day     int32
	hour    int32
	minute  int32
	second  int32
	errCode int
}

// newValveState returns an empty valve state.
func newValveState() *valveState {
	return &valveState{}
}

// isReady reports whether the device has authenticated.
func (s *valveState) isReady() bool {
	return s.authState == authStateAuthenticated
}

// u32 widens a raw device integer to uint32. The protocol reports unsigned
// counters that may exceed int32; the reference implementation casts.
func u32(v int32) uint32 { return uint32(v) } //nolint:gosec // protocol-defined widening

// u8 narrows a raw device integer to uint8 for time-of-day fields.
func u8(v int32) uint8 { return uint8(v) } //nolint:gosec // device sends u8-range values

// scalarSetter applies one scalar change to a valve state.
type scalarSetter func(*valveState, int32)

// scalarSetters maps device packet keys to their scalar setters, mirroring
// CsSignatureValvePacketParser::ApplyScalarChange.
var scalarSetters = map[string]scalarSetter{
	// Auth
	"as": func(s *valveState, raw int32) { s.authState = int(raw) },
	"ae": func(s *valveState, raw int32) { s.authAPIEnabled = raw != 0 },

	// General
	"gesa": func(s *valveState, raw int32) { s.serialNumberA = u32(raw) },
	"dlsa": func(s *valveState, raw int32) { s.serialNumberA = u32(raw) },
	"gesb": func(s *valveState, raw int32) { s.serialNumberB = u32(raw) },
	"dlsb": func(s *valveState, raw int32) { s.serialNumberB = u32(raw) },
	"gef":  func(s *valveState, raw int32) { s.firmwareVersion = u32(raw) },
	"dlf":  func(s *valveState, raw int32) { s.firmwareVersion = u32(raw) },
	"gedt": func(s *valveState, raw int32) { s.deviceType = int(raw) },
	"dlvt": func(s *valveState, raw int32) { s.deviceType = int(raw) },

	// Device list
	"dlr":  func(s *valveState, raw int32) { s.regenMotorInProgress = raw != 0 },
	"dli":  func(s *valveState, raw int32) { s.isTwinValve = raw != 0 },
	"dlvs": func(s *valveState, raw int32) { s.valveSeries = int(raw) },

	// Dashboard
	"dh":   func(s *valveState, raw int32) { s.hours = u8(raw) },
	"dm":   func(s *valveState, raw int32) { s.minutes = u8(raw) },
	"ds":   func(s *valveState, raw int32) { s.seconds = u8(raw) },
	"da":   func(s *valveState, raw int32) { s.amPM = int(raw) },
	"dbl":  applyBatteryLevel,
	"dtg":  func(s *valveState, raw int32) { s.totalGallons = u32(int32(float64(raw) / 100.0)) },
	"dtgr": func(s *valveState, raw int32) { s.totalGallonsRemaining = u32(int32(float64(raw) / 100.0)) },
	"dpfd": func(s *valveState, raw int32) { s.peakFlowDaily = float64(raw) / 100.0 },
	"dwh":  func(s *valveState, raw int32) { s.waterHardness = u32(raw) },
	"ddo":  func(s *valveState, raw int32) { s.dayOverride = u32(raw) },
	"dwu":  func(s *valveState, raw int32) { s.waterUsedToday = float64(raw) / 100.0 },
	"dwau": func(s *valveState, raw int32) { s.avgWaterUsed = float64(raw) / 100.0 },
	"dcdo": func(s *valveState, raw int32) { s.currentDayOverride = u32(raw) },
	"drth": func(s *valveState, raw int32) { s.regenTimeHours = u32(raw) },
	"drtm": func(s *valveState, raw int32) { s.regenTimeMinutes = u32(raw) },
	"drta": func(s *valveState, raw int32) { s.regenTimeAmPM = int(raw) },
	"drtr": func(s *valveState, raw int32) { s.regenTimeRemaining = u32(raw) },
	"drtt": func(s *valveState, raw int32) { s.regenTimeType = int(raw) },
	"drcp": func(s *valveState, raw int32) { s.regenCurrentPosition = u32(raw) },
	"dria": func(s *valveState, raw int32) { s.regenInAeration = raw != 0 },
	"drst": func(s *valveState, raw int32) { s.regenSoakTimer = u32(raw) },
	"dpe":  func(s *valveState, raw int32) { s.prefillEnabled = raw != 0 },
	"dpd":  func(s *valveState, raw int32) { s.prefillDuration = u32(raw) },
	"dps":  func(s *valveState, raw int32) { s.prefillSoakMode = raw != 0 },
	"dbtw": applyBrineTankWidth,
	"dbts": func(s *valveState, raw int32) { s.brineTankTotalSalt = u32(raw) },
	"dbtr": applyRemainingSalt,

	// Settings
	"asd":  func(s *valveState, raw int32) { s.daysUntilRegen = u32(raw) },
	"asr":  func(s *valveState, raw int32) { s.regenDayOverride = u32(raw) },
	"asar": func(s *valveState, raw int32) { s.autoReserveMode = int(raw) },
	"asrc": func(s *valveState, raw int32) { s.reserveCapacity = u32(raw) },
	"asrg": func(s *valveState, raw int32) { s.reserveCapacityGal = float64(raw) / 100.0 },
	"astg": func(s *valveState, raw int32) { s.totalGrains = u32(raw) },
	"asad": func(s *valveState, raw int32) { s.aerationDays = u32(raw) },
	"ascp": func(s *valveState, raw int32) { s.chlorinePulses = u32(raw) },
	"asdo": func(s *valveState, raw int32) { s.displayOff = int(raw) },
	"asnp": func(s *valveState, raw int32) { s.numPositions = u32(raw) },

	// History
	"shdo": func(s *valveState, raw int32) { s.daysInOperation = u32(raw) },
	"shdr": func(s *valveState, raw int32) { s.daysSinceLastRegen = u32(raw) },
	"shgs": func(s *valveState, raw int32) { s.gallonsSinceLastRegen = gallonCounterValue(s.firmwareVersion, raw) },
	"shrc": func(s *valveState, raw int32) { s.regenCounter = u32(raw) },
	"shrr": func(s *valveState, raw int32) { s.regenCounterReset = u32(raw) },
	"shgt": func(s *valveState, raw int32) { s.gallonsTotalizer = gallonCounterValue(s.firmwareVersion, raw) },
	"shgr": func(s *valveState, raw int32) { s.gallonsTotalizerReset = gallonCounterValue(s.firmwareVersion, raw) },

	// Global
	"gmtx": func(s *valveState, raw int32) { s.bleMtuTx = u32(raw) },
	"gmrx": func(s *valveState, raw int32) { s.bleMtuRx = u32(raw) },
	"gvs":  func(s *valveState, raw int32) { s.valveStatus = u32(raw) },
	"gve":  func(s *valveState, raw int32) { s.valveError = int(raw) },
	"gpf":  func(s *valveState, raw int32) { s.presentFlow = float64(raw) / 100.0 },
	"gra":  func(s *valveState, raw int32) { s.regenActive = raw != 0 },
	"grs":  func(s *valveState, raw int32) { s.regenState = int(raw) },
	"gips": func(s *valveState, raw int32) { s.initialPacket = raw != 0 },
	"gdfs": func(s *valveState, raw int32) { s.dataFullySent = raw != 0 },
}

// applyBatteryLevel decodes the raw millivolt battery level and derives the
// capacity percentage.
func applyBatteryLevel(s *valveState, raw int32) {
	s.batteryVoltage = float64(raw) / 1000.0
	s.batteryPercent = batteryCapacityPercent(s.batteryVoltage)
}

// applyBrineTankWidth records the brine tank diameter; a non-zero width
// marks the tank as set up.
func applyBrineTankWidth(s *valveState, raw int32) {
	s.brineTankWidth = int(raw)
	s.brineTankIsSetup = s.brineTankWidth != 0
}

// applyRemainingSalt decodes the remaining salt pounds. Firmware 611 and
// later report tenths of a pound.
func applyRemainingSalt(s *valveState, raw int32) {
	if s.firmwareVersion >= 611 {
		s.brineTankRemainingSalt = u32(int32(float64(raw)/10.0 + 0.5))
		return
	}
	s.brineTankRemainingSalt = u32(raw)
}

// arraySetter applies one array change to a valve state.
type arraySetter func(*valveState, value) bool

// arraySetters maps device packet keys to their array setters, mirroring
// CsSignatureValvePacketParser::ApplyArrayChange.
var arraySetters = map[string]arraySetter{
	"grp":  applyGraph(func(s *valveState, vals []float64) { s.peakFlowGraph = vals }),
	"ggd":  applyGraph(func(s *valveState, vals []float64) { s.gallonsDaily = vals }),
	"ggr":  applyGraph(func(s *valveState, vals []float64) { s.gallonsRegens = vals }),
	"din":  applyDealerString(func(s *valveState) *string { return &s.dealerName }),
	"dip":  applyDealerString(func(s *valveState) *string { return &s.dealerPhone }),
	"dia1": applyDealerString(func(s *valveState) *string { return &s.dealerAddr1 }),
	"dia2": applyDealerString(func(s *valveState) *string { return &s.dealerAddr2 }),
	"die":  applyDealerString(func(s *valveState) *string { return &s.dealerEmail }),
	"diw":  applyDealerWeb,
	"shel": applyErrorLogs,
}

// applyChanges applies a batch of decoded changes to the state. It reports
// whether any change mutated the state.
func (s *valveState) applyChanges(changes []change) bool {
	changed := false
	for i := range changes {
		if s.applyChange(&changes[i]) {
			changed = true
		}
	}
	return changed
}

// applyChange applies a single decoded change.
func (s *valveState) applyChange(c *change) bool {
	if setter, ok := scalarSetters[c.key]; ok {
		if c.value.kind != valueInt {
			return false
		}
		setter(s, c.value.intVal)
		return true
	}

	if setter, ok := arraySetters[c.key]; ok {
		return setter(s, c.value)
	}

	return false
}

// applyGraph converts a graph array setter into a value setter.
func applyGraph(assign func(*valveState, []float64)) arraySetter {
	return func(s *valveState, v value) bool {
		if !v.isArrayOfInt() {
			return false
		}
		assign(s, scaleGraph(v.intArray(), 100.0))
		return true
	}
}

// applyErrorLogs decodes the "shel" error log array.
func applyErrorLogs(s *valveState, v value) bool {
	if v.kind != valueArray {
		return false
	}

	logs := make([]errorLogEntry, 0, len(v.array))
	for _, item := range v.array {
		if item.kind != valueObject {
			continue
		}
		entry := errorLogEntry{}
		for key, field := range item.object {
			switch key {
			case "d":
				entry.day = field.intVal
			case "h":
				entry.hour = field.intVal
			case "m":
				entry.minute = field.intVal
			case "s":
				entry.second = field.intVal
			case "e":
				entry.errCode = int(field.intVal)
			}
		}
		logs = append(logs, entry)
	}
	s.errorLogs = logs
	return true
}

// applyDealerString decodes a dealer information string from an array of
// byte values with trailing NULs trimmed.
func applyDealerString(field func(*valveState) *string) arraySetter {
	return func(s *valveState, v value) bool {
		if v.kind != valueArray {
			return false
		}

		raw := make([]byte, 0, len(v.array))
		for _, item := range v.array {
			if item.kind != valueInt {
				return false
			}
			raw = append(raw, u8(item.intVal))
		}

		*field(s) = strings.TrimSpace(strings.TrimRight(string(raw), "\x00"))
		return true
	}
}

// applyDealerWeb decodes the dealer web field. It is the last dealer item:
// receiving it marks the initial data dump complete.
func applyDealerWeb(s *valveState, v value) bool {
	if !applyDealerString(func(s *valveState) *string { return &s.dealerWeb })(s, v) {
		return false
	}
	s.dataFullySent = true
	return true
}

// scaleGraph converts a graph of raw ints to scaled float values.
func scaleGraph(values []int32, divisor float64) []float64 {
	result := make([]float64, len(values))
	for i, v := range values {
		result[i] = float64(v) / divisor
	}
	return result
}

// entitySnapshot returns the published entity values keyed by entity object
// ID, matching the discovery components.
func (s *valveState) entitySnapshot() map[string]any {
	return map[string]any{
		"time":         fmt.Sprintf("%02d:%02d:%02d", s.hours%24, s.minutes%60, s.seconds%60),
		"regen_active": onOff(s.regenActive),
		"regen_step": regenStepString(s.deviceType, s.firmwareVersion,
			s.regenCurrentPosition, s.regenSoakTimer, s.isTwinValve, s.prefillSoakMode),
		"device_type":              valveTypeToString(s.deviceType),
		"firmware_version":         firmwareVersionToString(s.firmwareVersion),
		"present_flow":             roundTo(s.presentFlow, 2),
		"salt_remaining":           s.brineTankRemainingSalt,
		"aeration_days":            s.aerationDays,
		"battery_voltage":          roundTo(s.batteryVoltage, 3),
		"battery_percent":          s.batteryPercent,
		"total_gallons":            s.totalGallons,
		"total_gallons_remaining":  s.totalGallonsRemaining,
		"water_used_today":         roundTo(s.waterUsedToday, 2),
		"avg_water_used":           roundTo(s.avgWaterUsed, 2),
		"peak_flow_today":          roundTo(s.peakFlowDaily, 2),
		"water_hardness":           s.waterHardness,
		"days_until_regen":         s.daysUntilRegen,
		"days_since_last_regen":    s.daysSinceLastRegen,
		"gallons_since_last_regen": roundTo(s.gallonsSinceLastRegen, 2),
		"regen_counter":            s.regenCounter,
		"valve_error":              valveErrorToString(s.valveError),
	}
}

// attributes returns the full decoded state for the attributes topic.
func (s *valveState) attributes() map[string]any {
	attrs := map[string]any{
		"series":                       s.valveSeries,
		"serial_number_a":              s.serialNumberA,
		"serial_number_b":              s.serialNumberB,
		"device_type_id":               s.deviceType,
		"regen_motor_in_progress":      s.regenMotorInProgress,
		"is_twin_valve":                s.isTwinValve,
		"am_pm":                        s.amPM,
		"day_override":                 s.dayOverride,
		"current_day_override":         s.currentDayOverride,
		"regen_time":                   fmt.Sprintf("%02d:%02d %s", s.regenTimeHours, s.regenTimeMinutes, amPMString(s.regenTimeAmPM)),
		"regen_time_remaining":         s.regenTimeRemaining,
		"regen_state":                  s.regenState,
		"regen_in_aeration":            s.regenInAeration,
		"prefill_enabled":              s.prefillEnabled,
		"prefill_duration":             s.prefillDuration,
		"prefill_soak_mode":            s.prefillSoakMode,
		"brine_tank_width":             s.brineTankWidth,
		"brine_tank_is_setup":          s.brineTankIsSetup,
		"brine_tank_total_salt":        s.brineTankTotalSalt,
		"regen_day_override":           s.regenDayOverride,
		"auto_reserve_mode":            s.autoReserveMode,
		"reserve_capacity":             s.reserveCapacity,
		"reserve_capacity_gallons":     roundTo(s.reserveCapacityGal, 2),
		"total_grains":                 s.totalGrains,
		"chlorine_pulses":              s.chlorinePulses,
		"display_off":                  s.displayOff,
		"num_positions":                s.numPositions,
		"days_in_operation":            s.daysInOperation,
		"regen_counter_resettable":     s.regenCounterReset,
		"gallons_totalizer":            roundTo(s.gallonsTotalizer, 2),
		"gallons_totalizer_resettable": roundTo(s.gallonsTotalizerReset, 2),
		"dealer_name":                  s.dealerName,
		"dealer_phone":                 s.dealerPhone,
		"dealer_address1":              s.dealerAddr1,
		"dealer_address2":              s.dealerAddr2,
		"dealer_email":                 s.dealerEmail,
		"dealer_web":                   s.dealerWeb,
		"ble_mtu_tx":                   s.bleMtuTx,
		"ble_mtu_rx":                   s.bleMtuRx,
		"valve_status":                 s.valveStatus,
		"valve_error_code":             s.valveError,
		"initial_packet_sent":          s.initialPacket,
		"data_fully_sent":              s.dataFullySent,
		"error_log_count":              len(s.errorLogs),
	}

	if s.authState != 0 {
		attrs["auth_state"] = s.authState
	}

	// Trim empty dealer fields.
	for key, val := range attrs {
		if str, ok := val.(string); ok && str == "" {
			delete(attrs, key)
		}
	}

	return attrs
}

// onOff converts a boolean to an Home Assistant binary sensor state string.
func onOff(b bool) string {
	if b {
		return "ON"
	}
	return "OFF"
}

// amPMString formats a 0/1 AM/PM value.
func amPMString(v int) string {
	if v == 1 {
		return "PM"
	}
	return "AM"
}

// roundTo rounds a float to the given number of decimal places to keep
// published JSON stable.
func roundTo(v float64, decimals int) float64 {
	if decimals <= 0 {
		return float64(int64(v))
	}
	mult := 1.0
	for range decimals {
		mult *= 10
	}
	return float64(int64(v*mult+0.5)) / mult
}

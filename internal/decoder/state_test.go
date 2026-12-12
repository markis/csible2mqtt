package decoder

import "testing"

func TestApplyChangesScaling(t *testing.T) {
	state := newValveState()
	state.firmwareVersion = 611

	changes, err := decodePayload([]byte(`{"dbl":9500,"dtg":123456,"dpfd":250,"dwu":123,"dbtr":2500,"gpf":0,"gra":1,"grs":1,"gef":611}`))
	if err != nil {
		t.Fatalf("decodePayload failed: %v", err)
	}
	if !state.applyChanges(changes) {
		t.Fatal("applyChanges reported no changes")
	}

	if state.batteryVoltage != 9.5 {
		t.Errorf("batteryVoltage = %v, want 9.5", state.batteryVoltage)
	}
	if state.batteryPercent != 100 {
		t.Errorf("batteryPercent = %d, want 100", state.batteryPercent)
	}
	if state.totalGallons != 1234 {
		t.Errorf("totalGallons = %d, want 1234", state.totalGallons)
	}
	if state.peakFlowDaily != 2.5 {
		t.Errorf("peakFlowDaily = %v, want 2.5", state.peakFlowDaily)
	}
	if state.waterUsedToday != 1.23 {
		t.Errorf("waterUsedToday = %v, want 1.23", state.waterUsedToday)
	}
	// Firmware >= 611: dbtr is tenths of a pound.
	if state.brineTankRemainingSalt != 250 {
		t.Errorf("brineTankRemainingSalt = %d, want 250", state.brineTankRemainingSalt)
	}
	if !state.regenActive {
		t.Error("regenActive should be true")
	}
	if !state.isReady() && state.authState != 0 {
		t.Error("unexpected auth state handling")
	}
}

func TestApplyChangesSaltScalingLegacyFirmware(t *testing.T) {
	state := newValveState()
	state.firmwareVersion = 610

	changes, err := decodePayload([]byte(`{"dbtr":180}`))
	if err != nil {
		t.Fatalf("decodePayload failed: %v", err)
	}
	state.applyChanges(changes)

	// Firmware < 611: dbtr is raw pounds.
	if state.brineTankRemainingSalt != 180 {
		t.Errorf("brineTankRemainingSalt = %d, want 180", state.brineTankRemainingSalt)
	}
}

func TestApplyChangesGallonCounters(t *testing.T) {
	// Firmware >= 619: quarter gallons.
	state := newValveState()
	state.firmwareVersion = 619
	changes, _ := decodePayload([]byte(`{"shgs":400,"shgt":800}`))
	state.applyChanges(changes)
	if state.gallonsSinceLastRegen != 100 {
		t.Errorf("quarter-gallon scaling failed: %v", state.gallonsSinceLastRegen)
	}
	if state.gallonsTotalizer != 200 {
		t.Errorf("quarter-gallon scaling failed: %v", state.gallonsTotalizer)
	}

	// Firmware < 619: hundredths of a gallon.
	state = newValveState()
	state.firmwareVersion = 618
	changes, _ = decodePayload([]byte(`{"shgs":400,"shgt":800}`))
	state.applyChanges(changes)
	if state.gallonsSinceLastRegen != 4 {
		t.Errorf("hundredth-gallon scaling failed: %v", state.gallonsSinceLastRegen)
	}
	if state.gallonsTotalizer != 8 {
		t.Errorf("hundredth-gallon scaling failed: %v", state.gallonsTotalizer)
	}
}

func TestApplyChangesAuthAndDataDump(t *testing.T) {
	state := newValveState()

	// The dealer web field marks the initial dump complete.
	changes, err := decodePayload([]byte(`{"din":[67,104,97,110,100,108,101,114],"diw":[119,101,98]}`))
	if err != nil {
		t.Fatalf("decodePayload failed: %v", err)
	}
	if !state.applyChanges(changes) {
		t.Fatal("dealer info changes should apply")
	}
	if !state.dataFullySent {
		t.Error("diw must set dataFullySent")
	}
	if state.dealerName != "Chandler" {
		t.Errorf("dealerName = %q, want %q", state.dealerName, "Chandler")
	}

	// gdfs also marks the dump complete.
	state2 := newValveState()
	changes, _ = decodePayload([]byte(`{"gdfs":1}`))
	state2.applyChanges(changes)
	if !state2.dataFullySent {
		t.Error("gdfs must set dataFullySent")
	}

	// Auth state 2 means ready.
	state3 := newValveState()
	changes, _ = decodePayload([]byte(`{"as":2}`))
	state3.applyChanges(changes)
	if !state3.isReady() {
		t.Error("auth state 2 should be ready")
	}
}

func TestApplyChangesErrorLogs(t *testing.T) {
	state := newValveState()
	changes, err := decodePayload([]byte(`{"shel":[{"d":10,"h":3,"m":4,"s":5,"e":2}]}`))
	if err != nil {
		t.Fatalf("decodePayload failed: %v", err)
	}
	if !state.applyChanges(changes) {
		t.Fatal("error logs should apply")
	}
	if len(state.errorLogs) != 1 {
		t.Fatalf("Expected 1 error log, got %d", len(state.errorLogs))
	}
	if state.errorLogs[0].errCode != 2 {
		t.Errorf("Error code = %d, want 2", state.errorLogs[0].errCode)
	}
}

func TestApplyChangesUnknownKey(t *testing.T) {
	state := newValveState()
	changes, err := decodePayload([]byte(`{"unknown":1}`))
	if err != nil {
		t.Fatalf("decodePayload failed: %v", err)
	}
	if state.applyChanges(changes) {
		t.Error("Unknown keys should not report changes applied")
	}
}

func TestApplyChangesUint32Wraparound(t *testing.T) {
	// Serial numbers above INT32_MAX arrive as JSON numbers in
	// (INT32_MAX, UINT32_MAX]; they must wrap to the same bit pattern.
	state := newValveState()
	changes, err := decodePayload([]byte(`{"gesa":3000000000}`))
	if err != nil {
		t.Fatalf("decodePayload failed: %v", err)
	}
	if !state.applyChanges(changes) {
		t.Fatal("serial number change should apply")
	}
	if state.serialNumberA != 3000000000 {
		t.Errorf("serialNumberA = %d, want 3000000000", state.serialNumberA)
	}
}

func TestEntitySnapshot(t *testing.T) {
	state := newValveState()
	state.hours, state.minutes, state.seconds = 9, 5, 7
	state.deviceType = valveMeteredSoftener01
	state.firmwareVersion = 611
	state.regenCurrentPosition = 2
	state.regenActive = true
	state.presentFlow = 3.25
	state.brineTankRemainingSalt = 250
	state.valveError = 0

	snapshot := state.entitySnapshot()

	if got := snapshot["time"]; got != "09:05:07" {
		t.Errorf("time = %v, want 09:05:07", got)
	}
	if got := snapshot["regen_active"]; got != "ON" {
		t.Errorf("regen_active = %v, want ON", got)
	}
	if got := snapshot["regen_step"]; got != "Brine Draw" {
		t.Errorf("regen_step = %v, want Brine Draw", got)
	}
	if got := snapshot["device_type"]; got != "Metered Softener" {
		t.Errorf("device_type = %v, want Metered Softener", got)
	}
	if got := snapshot["firmware_version"]; got != testFirmwareString {
		t.Errorf("firmware_version = %v, want 6.11", got)
	}
	if got := snapshot["present_flow"]; got != 3.25 {
		t.Errorf("present_flow = %v, want 3.25", got)
	}
	if got := snapshot["salt_remaining"]; got != uint32(250) {
		t.Errorf("salt_remaining = %v (%T), want 250", got, got)
	}
	if got := snapshot["valve_error"]; got != "None" {
		t.Errorf("valve_error = %v, want None", got)
	}
}

func TestFirmwareVersionToString(t *testing.T) {
	tests := []struct {
		version uint32
		want    string
	}{
		{611, testFirmwareString},
		{619, "6.19"},
		{100, "1.00"},
		{7, "0.07"},
	}
	for _, test := range tests {
		if got := firmwareVersionToString(test.version); got != test.want {
			t.Errorf("firmwareVersionToString(%d) = %q, want %q", test.version, got, test.want)
		}
	}
}

func TestBatteryCapacityPercent(t *testing.T) {
	// Expected values computed from the C++ piecewise curve.
	tests := []struct {
		volts float64
		want  int
	}{
		{9.5, 100},
		{9.0, 95},
		{8.6, 85},
		{8.0, 52},
		{7.5, 22},
		{7.0, 10},
		{6.4, 0},
		{0, 0},
	}
	for _, test := range tests {
		if got := batteryCapacityPercent(test.volts); got != test.want {
			t.Errorf("batteryCapacityPercent(%v) = %d, want %d", test.volts, got, test.want)
		}
	}
}

func TestRegenStepString(t *testing.T) {
	tests := []struct {
		name      string
		valveType int
		fw        uint32
		position  uint32
		soakTimer uint32
		twin      bool
		soakMode  bool
		want      string
	}{
		{"softener service", valveMeteredSoftener01, 611, 0, 0, false, false, "Service"},
		{"softener brine draw", valveMeteredSoftener01, 611, 2, 0, false, false, "Brine Draw"},
		{"softener brine fill", valveMeteredSoftener03, 611, 4, 0, false, false, "Brine Fill"},
		{"sd backwash", valveMeteredSoftener19, 611, 1, 0, false, false, "Backwash"},
		{"sd second backwash", valveMeteredSoftener19, 611, 3, 0, false, false, "Second Backwash"},
		{"twin standby", valveMeteredSoftener19, 611, 0, 0, true, false, "Standby"},
		{"filter rest", valveBackwashingFilter04, 611, 2, 0, false, false, "Rest"},
		{"ultra chlorine feed", valveUltraFilter08, 611, 1, 0, false, false, "Chlorine Feed"},
		{"aeration air release", valveAerationFilter09, 611, 1, 0, false, false, "Air Release"},
		{"aeration air release fw609", valveAerationFilter10, 609, 1, 0, false, false, "Air Release"},
		{"aeration decompress fw610", valveAerationFilter10, 610, 1, 0, false, false, "Decompress"},
		{"shutoff position", valveMeteredSoftener01, 611, 9, 0, false, false, "Shutoff"},
		{"prefill soak override", valveMeteredSoftener01, 611, 1, 42, false, true, "Brine Soak"},
	}
	for _, test := range tests {
		if got := regenStepString(test.valveType, test.fw, test.position, test.soakTimer, test.twin, test.soakMode); got != test.want {
			t.Errorf("%s: regenStepString() = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestValveErrorToString(t *testing.T) {
	if got := valveErrorToString(2); got != "Lost Home" {
		t.Errorf("valveErrorToString(2) = %q, want %q", got, "Lost Home")
	}
	if got := valveErrorToString(0xC0); got != "Regen Aborted On Battery" {
		t.Errorf("valveErrorToString(0xC0) = %q, want %q", got, "Regen Aborted On Battery")
	}
	if got := valveErrorToString(0); got != "None" {
		t.Errorf("valveErrorToString(0) = %q, want %q", got, "None")
	}
}

func TestDecodePayloadValueKinds(t *testing.T) {
	changes, err := decodePayload([]byte(`{"i":1,"b":true,"s":"text","a":[1,2],"o":{"k":1}}`))
	if err != nil {
		t.Fatalf("decodePayload failed: %v", err)
	}
	if len(changes) != 5 {
		t.Fatalf("Expected 5 changes, got %d", len(changes))
	}

	byKey := make(map[string]value, len(changes))
	for _, c := range changes {
		byKey[c.key] = c.value
	}

	if byKey["i"].kind != valueInt || byKey["i"].intVal != 1 {
		t.Errorf("int change decoded wrong: %+v", byKey["i"])
	}
	if byKey["b"].kind != valueInt || byKey["b"].intVal != 1 {
		t.Errorf("bool change decoded wrong: %+v", byKey["b"])
	}
	if byKey["s"].kind != valueBytes || string(byKey["s"].bytes) != "text" {
		t.Errorf("string change decoded wrong: %+v", byKey["s"])
	}
	if byKey["a"].kind != valueArray || len(byKey["a"].array) != 2 {
		t.Errorf("array change decoded wrong: %+v", byKey["a"])
	}
	if byKey["o"].kind != valueObject || byKey["o"].object["k"].intVal != 1 {
		t.Errorf("object change decoded wrong: %+v", byKey["o"])
	}
}

func TestDecodePayloadRejectsInvalid(t *testing.T) {
	if _, err := decodePayload(nil); err == nil {
		t.Error("Expected error for nil payload")
	}
	if _, err := decodePayload([]byte("")); err == nil {
		t.Error("Expected error for empty payload")
	}
	if _, err := decodePayload([]byte("[1,2,3]")); err == nil {
		t.Error("Expected error for non-object payload")
	}
	if _, err := decodePayload([]byte(`{"n":null}`)); err == nil {
		t.Error("Expected error for object with no decodable values")
	}
}

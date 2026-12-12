package decoder

import "fmt"

// Authentication states reported via the "as" key.
const (
	authStateUnauthenticated   = 1
	authStateAuthenticated     = 2
	authStateRateLimited       = 3
	authStateAuthRequestTimout = 4
)

// Valve type identifiers reported via the "gedt"/"dlvt" keys.
const (
	valveUnknown             = 0
	valveMeteredSoftener01   = 1
	valveTimeclockSoftener02 = 2
	valveMeteredSoftener03   = 3
	valveBackwashingFilter04 = 4
	valveBackwashingFilter05 = 5
	valveHydroxRFilter06     = 6
	valveReactRFilter07      = 7
	valveUltraFilter08       = 8
	valveAerationFilter09    = 9
	valveAerationFilter10    = 10
	valveAerationFilter11    = 11
	valveAerationFilter12    = 12
	valveAerationFilter13    = 13
	valveAerationFilter14    = 14
	valveAerationFilter15    = 15
	valveAerationFilter16    = 16
	valveMeteredSoftener17   = 17
	valveBackwashingFilter18 = 18
	valveMeteredSoftener19   = 19
	valveBackwashingFilter20 = 20
	valveMeteredSoftener21   = 21
	valveBackwashingFilter22 = 22
	valveAerationFilter23    = 23
	valveAerationFilter24    = 24
	valveAerationFilter25    = 25
	valveBackwashingFilter26 = 26
	valveBackwashingFilter27 = 27
	// shutoffPosition is the regen position that reports "Shutoff".
	shutoffPosition = 9
)

// valveTypeToString returns the human-readable valve type, mirroring
// CsSignatureValveTypeToString.
func valveTypeToString(valveType int) string {
	switch valveType {
	case valveMeteredSoftener01, valveMeteredSoftener03, valveMeteredSoftener17,
		valveMeteredSoftener19, valveMeteredSoftener21:
		return "Metered Softener"
	case valveTimeclockSoftener02:
		return "Timeclock Softener"
	case valveBackwashingFilter04, valveBackwashingFilter05, valveBackwashingFilter18,
		valveBackwashingFilter20, valveBackwashingFilter22, valveBackwashingFilter26,
		valveBackwashingFilter27:
		return "Backwashing Filter"
	case valveHydroxRFilter06:
		return "HydroxR Filter"
	case valveReactRFilter07:
		return "ReactR Filter"
	case valveUltraFilter08:
		return "Ultra Filter"
	case valveAerationFilter09, valveAerationFilter10, valveAerationFilter11,
		valveAerationFilter12, valveAerationFilter13, valveAerationFilter14,
		valveAerationFilter15, valveAerationFilter16, valveAerationFilter23,
		valveAerationFilter24, valveAerationFilter25:
		return "Aeration Filter"
	default:
		return "Unknown"
	}
}

// isSdMeteredSoftener mirrors CsSignatureValveTypeIsSdMeteredSoftener.
func isSdMeteredSoftener(valveType int, isTwinValve bool) bool {
	if isTwinValve {
		return true
	}
	return valveType == valveMeteredSoftener17 ||
		valveType == valveMeteredSoftener19 ||
		valveType == valveMeteredSoftener21
}

// regenStepStrings mirrors CsSignatureValveRegenStepStrings.
const (
	regenStepUnknown         = "Unknown"
	regenStepBrineSoak       = "Brine Soak"
	regenStepService         = "Service"
	regenStepStandby         = "Standby"
	regenStepBackwash        = "Backwash"
	regenStepBackwash2       = "Second Backwash"
	regenStepBrineDraw       = "Brine Draw"
	regenStepRapidRinse      = "Rapid Rinse"
	regenStepBrineFill       = "Brine Fill"
	regenStepRest            = "Rest"
	regenStepChlorineFeed    = "Chlorine Feed"
	regenStepAirRelease      = "Air Release"
	regenStepAirDraw         = "Air Draw"
	regenStepChlorineContact = "Chlorine Contact"
	regenStepDecompress      = "Decompress"
	regenStepShutoff         = "Shutoff"
)

// regenStepString resolves the current regeneration step name, mirroring
// CsSignatureValveTypeGetRegenStepString.
func regenStepString(valveType int, firmwareVersion, regenPosition, soakTimer uint32, isTwinValve, isPreFillSoakMode bool) string {
	// Pre-fill soak override.
	if isPreFillSoakMode && soakTimer != 0 {
		return regenStepBrineSoak
	}

	if regenPosition == shutoffPosition {
		return regenStepShutoff
	}

	// SD Metered Softener.
	if isSdMeteredSoftener(valveType, isTwinValve) {
		return sdMeteredSoftenerStep(regenPosition, isTwinValve)
	}

	// Firmware-based decompress logic.
	if firmwareVersion >= 610 &&
		(valveType == valveAerationFilter10 ||
			valveType == valveAerationFilter12 ||
			valveType == valveAerationFilter16) {
		return aerationDecompressStep(regenPosition)
	}

	switch valveType {
	case valveMeteredSoftener01, valveTimeclockSoftener02, valveMeteredSoftener03:
		return softenerStep(regenPosition)

	case valveBackwashingFilter04, valveBackwashingFilter05, valveHydroxRFilter06,
		valveReactRFilter07, valveBackwashingFilter18, valveBackwashingFilter20,
		valveBackwashingFilter22, valveBackwashingFilter26, valveBackwashingFilter27:
		return backwashFilterStep(regenPosition)

	case valveUltraFilter08:
		return ultraFilterStep(regenPosition)

	case valveAerationFilter09, valveAerationFilter11:
		return aerationBasicStep(regenPosition)

	case valveAerationFilter10, valveAerationFilter12, valveAerationFilter16:
		return aerationVariantStep(regenPosition)

	default:
		return regenStepUnknown
	}
}

// positionStep resolves a step from a position-to-step table.
func positionStep(regenPosition uint32, steps map[uint32]string) string {
	if step, ok := steps[regenPosition]; ok {
		return step
	}
	return regenStepUnknown
}

// sdMeteredSoftenerStep returns the SD metered softener step names.
func sdMeteredSoftenerStep(regenPosition uint32, isTwinValve bool) string {
	if regenPosition == 0 {
		if isTwinValve {
			return regenStepStandby
		}
		return regenStepService
	}
	return positionStep(regenPosition, map[uint32]string{
		1: regenStepBackwash,
		2: regenStepBrineDraw,
		3: regenStepBackwash2,
		4: regenStepRapidRinse,
		5: regenStepBrineFill,
	})
}

// softenerStep returns the residential softener step names.
func softenerStep(regenPosition uint32) string {
	return positionStep(regenPosition, map[uint32]string{
		0: regenStepService,
		1: regenStepBackwash,
		2: regenStepBrineDraw,
		3: regenStepRapidRinse,
		4: regenStepBrineFill,
	})
}

// backwashFilterStep returns the backwashing filter step names.
func backwashFilterStep(regenPosition uint32) string {
	return positionStep(regenPosition, map[uint32]string{
		0: regenStepService,
		1: regenStepBackwash,
		2: regenStepRest,
		3: regenStepRapidRinse,
	})
}

// ultraFilterStep returns the ultra filter step names.
func ultraFilterStep(regenPosition uint32) string {
	return positionStep(regenPosition, map[uint32]string{
		0: regenStepService,
		1: regenStepChlorineFeed,
		2: regenStepRest,
		3: regenStepBackwash,
	})
}

// aerationBasicStep returns the basic aeration filter step names.
func aerationBasicStep(regenPosition uint32) string {
	return positionStep(regenPosition, map[uint32]string{
		0: regenStepService,
		1: regenStepAirRelease,
		2: regenStepBackwash,
		3: regenStepRest,
		4: regenStepRapidRinse,
		5: regenStepAirDraw,
	})
}

// aerationVariantStep returns the aeration variant (no decompress) step names.
func aerationVariantStep(regenPosition uint32) string {
	return positionStep(regenPosition, map[uint32]string{
		0: regenStepService,
		1: regenStepAirRelease,
		2: regenStepBackwash,
		3: regenStepRest,
		4: regenStepAirDraw,
		5: regenStepRapidRinse,
	})
}

// aerationDecompressStep returns the firmware-610+ decompress step names.
func aerationDecompressStep(regenPosition uint32) string {
	return positionStep(regenPosition, map[uint32]string{
		0: regenStepService,
		1: regenStepDecompress,
		2: regenStepAirRelease,
		3: regenStepBackwash,
		4: regenStepRest,
		5: regenStepAirDraw,
		6: regenStepRapidRinse,
	})
}

// valveErrorToString returns a human-readable valve error description.
func valveErrorToString(errCode int) string {
	switch errCode {
	case 0:
		return "None"
	case 2:
		return "Lost Home"
	case 3:
		return "Not Seeing Slots (Normal Motor Current)"
	case 4:
		return "Unable To Find Homing Slot"
	case 5:
		return "Not Seeing Slots (High Motor Current)"
	case 6:
		return "Not Seeing Slots (No Motor Current)"
	case 7:
		return "Twedo Motor Timeout"
	case 0xC0:
		return "Regen Aborted On Battery"
	case 0xC1:
		return "Power Debounced"
	default:
		return fmt.Sprintf("Unknown (%d)", errCode)
	}
}

// firmwareVersionToString formats a numeric firmware version like 611 as
// "6.11", mirroring CsCoreUtils::FirmwareVersionToString.
func firmwareVersionToString(version uint32) string {
	return fmt.Sprintf("%d.%02d", version/100, version%100)
}

// batteryCapacityPercent converts a battery voltage to a capacity
// percentage, mirroring CsSignatureValvePacketParser::GetBatteryCapacity.
func batteryCapacityPercent(volts float64) int {
	switch {
	case volts >= 9.50:
		return 100
	case volts >= 8.91:
		return int(100.0 - (9.5-volts)*8.78)
	case volts >= 8.48:
		return int(94.78 - (8.91-volts)*30.26)
	case volts >= 7.43:
		return int(81.84 - (8.48-volts)*60.47)
	case volts >= 6.50:
		return int(18.68 - (7.43-volts)*20.02)
	default:
		return 0
	}
}

// firstQuarterGallonFirmwareVersion is the first firmware that reports
// gallon counters in quarter gallons instead of hundredths.
const firstQuarterGallonFirmwareVersion = 619

// gallonCounterValue converts a raw gallon counter, applying the firmware
// dependent divisor, mirroring CsSignatureValvePacketParser::ConvertGallonCounter.
func gallonCounterValue(firmwareVersion uint32, raw int32) float64 {
	divisor := 100.0
	if firmwareVersion >= firstQuarterGallonFirmwareVersion {
		divisor = 4.0
	}
	return float64(u32(raw)) / divisor
}

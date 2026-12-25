package exporter

import "time"

type HomeAssistantValues struct {
	CapturedAt             time.Time `json:"captured_at"`
	Up                     bool      `json:"up"`
	UptimeSeconds          *float64  `json:"uptime_seconds"`
	WANReceivedBits        *float64  `json:"wan_received_bits_per_second"`
	WANTransmittedBits     *float64  `json:"wan_transmitted_bits_per_second"`
	ActiveClients          *int      `json:"active_clients"`
	WiFiClients            *int      `json:"wifi_clients"`
	CPUUsagePercent        *float64  `json:"cpu_usage_percent"`
	MainTemperatureCelsius *float64  `json:"main_temperature_celsius"`
}

func HomeAssistantState(snapshot Snapshot) HomeAssistantValues {
	summary := summarize(snapshot)
	values := HomeAssistantValues{
		CapturedAt:         summary.CapturedAt,
		Up:                 summary.Up,
		UptimeSeconds:      summary.UptimeSeconds,
		WANReceivedBits:    summary.WAN.ReceivedBitsPerSecond,
		WANTransmittedBits: summary.WAN.TransmittedBitsPerSecond,
		ActiveClients:      summary.ActiveClients,
		WiFiClients:        summary.WiFiClients,
		CPUUsagePercent:    summary.CPUUsagePercent,
	}
	if snapshot.Profile == "sagemcom-fast5688b-25.1.22" {
		if raw, ok := summary.Temperature["main"]; ok {
			temperature := raw / 1000
			values.MainTemperatureCelsius = &temperature
		}
	}
	return values
}

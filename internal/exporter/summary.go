package exporter

import (
	"math"
	"strings"
	"time"

	"github.com/SR-G/bbox-exporter-ng/internal/bbox"
)

type trafficSummary struct {
	ReceivedBytes            *float64 `json:"received_bytes"`
	TransmittedBytes         *float64 `json:"transmitted_bytes"`
	ReceivedBitsPerSecond    *float64 `json:"received_bits_per_second"`
	TransmittedBitsPerSecond *float64 `json:"transmitted_bits_per_second"`
}

type summary struct {
	CapturedAt             time.Time                   `json:"captured_at"`
	Up                     bool                        `json:"up"`
	Device                 bbox.DeviceIdentity         `json:"device"`
	Profile                string                      `json:"profile"`
	ProfileSelectionStatus bbox.ProfileSelectionStatus `json:"profile_selection_status"`
	DeviceStatus           *float64                    `json:"device_status"`
	UptimeSeconds          *float64                    `json:"uptime_seconds"`
	WAN                    trafficSummary              `json:"wan"`
	LAN                    trafficSummary              `json:"lan"`
	ActiveClients          *int                        `json:"active_clients"`
	ConnectedDevices       *float64                    `json:"connected_devices"`
	WiFiClients            *int                        `json:"wifi_clients"`
	CPUUsagePercent        *float64                    `json:"cpu_usage_percent"`
	CPUTime                map[string]float64          `json:"cpu_time"`
	Memory                 map[string]float64          `json:"memory"`
	Temperature            map[string]float64          `json:"temperature"`
	Warnings               []string                    `json:"warnings,omitempty"`
	Errors                 []string                    `json:"errors,omitempty"`
	CollectErrorsTotal     uint64                      `json:"collect_errors_total"`
}

func summarize(snapshot Snapshot) summary {
	result := summary{
		CapturedAt:             snapshot.CapturedAt,
		Up:                     snapshot.Up,
		Device:                 snapshot.Device,
		Profile:                snapshot.Profile,
		ProfileSelectionStatus: snapshot.ProfileSelectionStatus,
		CPUUsagePercent:        snapshot.cpuUsagePercent,
		Warnings:               snapshot.Warnings,
		Errors:                 snapshot.Errors,
		CollectErrorsTotal:     snapshot.CollectErrorsTotal,
		CPUTime:                make(map[string]float64),
		Memory:                 make(map[string]float64),
		Temperature:            make(map[string]float64),
	}
	var active, wifi, hosts, activeSamples int
	wifiKnown := true
	ports := make(map[string]bool)
	rxPorts := make(map[string]float64)
	txPorts := make(map[string]float64)
	var connected *float64
	for _, sample := range snapshot.Metrics {
		value := sample.Value
		switch sample.Name {
		case "bbox_device_status":
			result.DeviceStatus = &value
		case "bbox_device_uptime_seconds":
			result.UptimeSeconds = &value
		case "bbox_wan_received_bytes":
			result.WAN.ReceivedBytes = &value
		case "bbox_wan_transmitted_bytes":
			result.WAN.TransmittedBytes = &value
		case "bbox_wan_received_bandwidth_bits_per_second":
			result.WAN.ReceivedBitsPerSecond = &value
		case "bbox_wan_transmitted_bandwidth_bits_per_second":
			result.WAN.TransmittedBitsPerSecond = &value
		case "bbox_lan_received_bytes":
			result.LAN.ReceivedBytes = &value
		case "bbox_lan_transmitted_bytes":
			result.LAN.TransmittedBytes = &value
		case "bbox_lan_connected_devices":
			connected = &value
		case "bbox_host_info":
			hosts++
		case "bbox_host_active":
			activeSamples++
			if value == 1 {
				active++
				link := strings.ToLower(strings.TrimSpace(sample.Labels["link"]))
				if link == "" {
					wifiKnown = false
				} else if strings.HasPrefix(link, "wifi") || strings.HasPrefix(link, "wi-fi") {
					wifi++
				}
			} else if value != 0 {
				wifiKnown = false
				activeSamples--
			}
		case "bbox_device_cpu":
			result.CPUTime[sample.Labels["mode"]] = value
		case "bbox_device_memory":
			result.Memory[sample.Labels["kind"]] = value
		case "bbox_device_temperature":
			result.Temperature[sample.Labels["sensor"]] = value
		}
		if strings.HasPrefix(sample.Name, "bbox_lan_port_") {
			port := sample.Labels["port"]
			ports[port] = true
			switch sample.Name {
			case "bbox_lan_port_received_bandwidth_bits_per_second":
				rxPorts[port] = value
			case "bbox_lan_port_transmitted_bandwidth_bits_per_second":
				txPorts[port] = value
			}
		}
	}
	if snapshot.hostsListAvailable && hosts == activeSamples && connected != nil && *connected == float64(active) {
		result.ActiveClients = &active
		result.ConnectedDevices = connected
		if wifiKnown {
			result.WiFiClients = &wifi
		}
	}
	portDataValid := len(ports) > 0
	for _, warning := range snapshot.Warnings {
		if strings.HasPrefix(warning, "lan.stats.port[") || strings.HasPrefix(warning, "lan_stats.port.") || strings.HasPrefix(warning, "lan_stats.lan.stats.port:") {
			portDataValid = false
		}
	}
	if portDataValid {
		result.LAN.ReceivedBitsPerSecond = sumPortRates(ports, rxPorts)
		result.LAN.TransmittedBitsPerSecond = sumPortRates(ports, txPorts)
	}
	return result
}

func cpuUsage(previous, current Snapshot) *float64 {
	if !current.CapturedAt.After(previous.CapturedAt) {
		return nil
	}
	times := func(snapshot Snapshot) map[string]float64 {
		values := make(map[string]float64)
		for _, sample := range snapshot.Metrics {
			if sample.Name == "bbox_device_cpu" && sample.Labels["mode"] != "" && sample.Labels["mode"] != "total" {
				values[sample.Labels["mode"]] = sample.Value
			}
		}
		return values
	}
	before, after := times(previous), times(current)
	if len(before) < 2 || len(before) != len(after) {
		return nil
	}
	if _, ok := before["idle"]; !ok {
		return nil
	}
	var total, busy float64
	for mode, value := range after {
		old, ok := before[mode]
		if !ok || value < old {
			return nil
		}
		delta := value - old
		total += delta
		if mode != "idle" {
			busy += delta
		}
	}
	if total <= 0 || math.IsInf(total, 0) || math.IsInf(busy, 0) {
		return nil
	}
	percent := 100 * (busy / total)
	return &percent
}

func sumPortRates(ports map[string]bool, values map[string]float64) *float64 {
	var total float64
	for port := range ports {
		value, ok := values[port]
		if !ok || port == "" {
			return nil
		}
		total += value
	}
	if math.IsInf(total, 0) || math.IsNaN(total) {
		return nil
	}
	return &total
}

package exporter

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/SR-G/bbox-exporter-ng/internal/bbox"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog"
)

func TestJSONSummary(t *testing.T) {
	captured := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	snapshot := Snapshot{
		CapturedAt: captured, Up: true, Profile: "test", ProfileSelectionStatus: bbox.PROFILE_EXACT,
		Device:             bbox.DeviceIdentity{Manufacturer: "Sagemcom", Model: "router", ModelClass: "class", Firmware: "1", APIVersion: "v1", HardwareRevision: "2", SerialNumber: "123"},
		hostsListAvailable: true,
		Metrics: []bbox.MetricSample{
			{Name: "bbox_device_status", Value: 1},
			{Name: "bbox_device_uptime_seconds", Value: 42},
			{Name: "bbox_wan_received_bytes", Value: 100},
			{Name: "bbox_wan_transmitted_bytes", Value: 200},
			{Name: "bbox_wan_received_bandwidth_bits_per_second", Value: 300},
			{Name: "bbox_wan_transmitted_bandwidth_bits_per_second", Value: 400},
			{Name: "bbox_lan_received_bytes", Value: 500},
			{Name: "bbox_lan_transmitted_bytes", Value: 600},
			{Name: "bbox_lan_port_received_bandwidth_bits_per_second", Labels: map[string]string{"port": "1"}, Value: 10},
			{Name: "bbox_lan_port_received_bandwidth_bits_per_second", Labels: map[string]string{"port": "2"}, Value: 20},
			{Name: "bbox_lan_port_transmitted_bandwidth_bits_per_second", Labels: map[string]string{"port": "1"}, Value: 30},
			{Name: "bbox_lan_port_transmitted_bandwidth_bits_per_second", Labels: map[string]string{"port": "2"}, Value: 40},
			{Name: "bbox_host_info"},
			{Name: "bbox_host_info"},
			{Name: "bbox_host_info"},
			{Name: "bbox_host_active", Labels: map[string]string{"link": "Wi-Fi 6"}, Value: 1},
			{Name: "bbox_host_active", Labels: map[string]string{"link": "Ethernet"}, Value: 1},
			{Name: "bbox_host_active", Labels: map[string]string{"link": "Wifi 5"}, Value: 0},
			{Name: "bbox_lan_connected_devices", Value: 2},
			{Name: "bbox_device_cpu", Labels: map[string]string{"mode": "idle"}, Value: 123},
			{Name: "bbox_device_memory", Labels: map[string]string{"kind": "free"}, Value: 456},
			{Name: "bbox_device_temperature", Labels: map[string]string{"sensor": "main"}, Value: 47000},
			{Name: "unrelated", Value: 999},
		},
	}
	store := NewStore()
	poller := NewPoller(context.Background(), store, func(context.Context) Snapshot { return snapshot }, PollerConfig{
		Interval: time.Hour, CaptureTimeout: time.Second,
	}, zerolog.Nop())
	defer poller.Close()
	handler := NewHTTPServer(poller, store, prometheus.NewRegistry(), HTTPConfig{
		MetricsPath: "/metrics", JSONPath: "/custom-json",
	}, zerolog.Nop()).Handler()
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("GET %s: status %d, headers %v", path, response.Code, response.Header())
		}
		return response
	}
	response := get("/custom-json?view=summary")
	var got map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := `{"captured_at":"2026-01-02T03:04:05Z","up":true,"device":{"manufacturer":"Sagemcom","model":"router","model_class":"class","firmware":"1","api_version":"v1","hardware_revision":"2","serial_number":"123"},"profile":"test","profile_selection_status":"exact","device_status":1,"uptime_seconds":42,"wan":{"received_bytes":100,"transmitted_bytes":200,"received_bits_per_second":300,"transmitted_bits_per_second":400},"lan":{"received_bytes":500,"transmitted_bytes":600,"received_bits_per_second":30,"transmitted_bits_per_second":70},"active_clients":2,"connected_devices":2,"wifi_clients":1,"cpu_usage_percent":null,"cpu_time":{"idle":123},"memory":{"free":456},"temperature":{"main":47000},"collect_errors_total":0}`
	var expected map[string]any
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("summary = %s; want %s", response.Body.String(), want)
	}
	full := get("/custom-json").Body.Bytes()
	expectedFull, err := json.Marshal(store.Current())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.TrimSpace(full), expectedFull) {
		t.Fatalf("full snapshot changed: %s", full)
	}
}

func TestSummaryCPUUsage(t *testing.T) {
	makeSnapshot := func(second int, idle, user float64) Snapshot {
		return Snapshot{
			CapturedAt: time.Unix(int64(second), 0),
			Metrics: []bbox.MetricSample{
				{Name: "bbox_device_cpu", Labels: map[string]string{"mode": "idle"}, Value: idle},
				{Name: "bbox_device_cpu", Labels: map[string]string{"mode": "user"}, Value: user},
				{Name: "bbox_device_cpu", Labels: map[string]string{"mode": "total"}, Value: 999},
			},
		}

	}
	store := NewStore()
	store.Publish(makeSnapshot(1, 100, 50))
	if summarize(store.Current()).CPUUsagePercent != nil {
		t.Fatal("first capture cannot provide CPU utilization")
	}
	store.Publish(makeSnapshot(2, 175, 75))
	if got := summarize(store.Current()).CPUUsagePercent; got == nil || *got != 25 {
		t.Fatalf("CPU utilization = %v, want 25", got)
	}
	store.Publish(makeSnapshot(3, 1, 1))
	if summarize(store.Current()).CPUUsagePercent != nil {
		t.Fatal("reset CPU counters must not produce utilization")
	}
}

func TestHomeAssistantStatePreservesUnknownAndConvertsKnownTemperature(t *testing.T) {
	store := NewStore()
	snapshot := Snapshot{
		CapturedAt: time.Now(), Up: false, Profile: "sagemcom-fast5688b-25.1.22",
		Metrics: []bbox.MetricSample{
			{Name: "bbox_device_temperature", Labels: map[string]string{"sensor": "main"}, Value: 42414},
			{Name: "bbox_wan_received_bandwidth_bits_per_second", Value: 125},
		},
	}
	store.Publish(snapshot)
	state := HomeAssistantState(store.Current())
	if state.MainTemperatureCelsius == nil || *state.MainTemperatureCelsius != 42.414 || state.WANReceivedBits == nil || *state.WANReceivedBits != 125 {
		t.Fatalf("incorrect converted state: %+v", state)
	}
	if state.Up || state.ActiveClients != nil || state.CPUUsagePercent != nil || state.WANTransmittedBits != nil {
		t.Fatalf("partial data incorrectly became valid: %+v", state)
	}
	snapshot.Profile = "unknown"
	store.Publish(snapshot)
	if HomeAssistantState(store.Current()).MainTemperatureCelsius != nil {
		t.Fatal("temperature units are unknown for unsupported profiles")
	}
}

func TestSummaryCollectErrorsTotal(t *testing.T) {
	store := NewStore()
	store.Publish(Snapshot{Up: false})
	store.Publish(Snapshot{Up: true})
	store.Publish(Snapshot{Up: false})

	got := summarize(store.Current())
	if got.CollectErrorsTotal != 2 {
		t.Fatalf("collect errors total = %d, want 2", got.CollectErrorsTotal)
	}
}

func TestSummaryUnavailableAndZeroValues(t *testing.T) {
	snapshot := Snapshot{Metrics: []bbox.MetricSample{
		{Name: "bbox_lan_connected_devices", Value: 0},
		{Name: "bbox_wan_received_bytes", Value: 0},
		{Name: "bbox_lan_port_received_bandwidth_bits_per_second", Labels: map[string]string{"port": "1"}, Value: 0},
		{Name: "bbox_lan_port_transmitted_bytes", Labels: map[string]string{"port": "2"}, Value: 1},
	}}
	got := summarize(snapshot)
	if got.ActiveClients != nil || got.ConnectedDevices != nil || got.WiFiClients != nil || got.LAN.ReceivedBitsPerSecond != nil {
		t.Fatalf("missing data presented as available: %+v", got)
	}
	if got.WAN.ReceivedBytes == nil || *got.WAN.ReceivedBytes != 0 || got.WAN.TransmittedBytes != nil {
		t.Fatalf("zero and missing values confused: %+v", got.WAN)
	}
	snapshot.hostsListAvailable = true
	got = summarize(snapshot)
	if got.ActiveClients == nil || *got.ActiveClients != 0 || got.WiFiClients == nil || *got.WiFiClients != 0 {
		t.Fatalf("valid empty host list not counted: %+v", got)
	}
	snapshot.Metrics = append(snapshot.Metrics, bbox.MetricSample{Name: "bbox_host_info"})
	got = summarize(snapshot)
	if got.ActiveClients != nil || got.ConnectedDevices != nil || got.WiFiClients != nil {
		t.Fatalf("missing host active state counted as zero: %+v", got)
	}
}

func TestSummaryMissingLinkAndMalformedPort(t *testing.T) {
	snapshot := Snapshot{
		hostsListAvailable: true,
		Warnings:           []string{"lan_stats.port.rx.bandwidth: invalid"},
		Metrics: []bbox.MetricSample{
			{Name: "bbox_lan_connected_devices", Value: 1},
			{Name: "bbox_host_info"},
			{Name: "bbox_host_active", Value: 1},
			{Name: "bbox_lan_port_received_bandwidth_bits_per_second", Labels: map[string]string{"port": "1"}, Value: 100},
			{Name: "bbox_lan_port_transmitted_bandwidth_bits_per_second", Labels: map[string]string{"port": "1"}, Value: 200},
		},
	}
	got := summarize(snapshot)
	if got.ActiveClients == nil || *got.ActiveClients != 1 || got.WiFiClients != nil {
		t.Fatalf("missing link affected counts incorrectly: %+v", got)
	}
	if got.LAN.ReceivedBitsPerSecond != nil || got.LAN.TransmittedBitsPerSecond != nil {
		t.Fatalf("malformed port data treated as complete: %+v", got.LAN)
	}
}

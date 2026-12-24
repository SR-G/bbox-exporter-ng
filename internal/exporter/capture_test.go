package exporter

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rs/zerolog"

	"github.com/SR-G/bbox-exporter-ng/internal/bbox"
)

func TestCaptureTakesUnreportedManufacturerFromProfile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == bbox.API_PREFIX+"/device" {
			_, _ = io.WriteString(writer, `[{"device":{"modelname":"F@st5688b","running":{"version":"25.1.22"}}}]`)
			return
		}
		_, _ = io.WriteString(writer, `[]`)
	}))
	defer server.Close()

	client, err := bbox.NewClient(bbox.ClientConfig{BaseURL: server.URL, Password: "test-secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	snapshot := NewCaptureFunc(client, "", 2, zerolog.Nop())(context.Background())
	if snapshot.Device.Manufacturer != "Sagemcom" || snapshot.Metrics[0].Labels["manufacturer"] != "Sagemcom" {
		t.Fatalf("manufacturer = %q, labels = %v", snapshot.Device.Manufacturer, snapshot.Metrics[0].Labels)
	}
}

func TestCaptureExportsReportedIdentityFieldsAndLogsFieldMismatches(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == bbox.API_PREFIX+"/login" {
			http.SetCookie(writer, &http.Cookie{Name: "session", Value: "test-session", Path: "/"})
			writer.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(writer, `{}`)
			return
		}

		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case bbox.API_PREFIX + "/device":
			_, _ = io.WriteString(writer, `[{"device":{"modelname":"F@st 5688b","modelclass":"router","identity":{"manufacturerName":"SAGEMCOM","firmwareVersion":"25.1.24"},"main":{"version":"25.1.22"},"running":{"version":"25.1.23"},"hwRevision":2,"serialnumber":"012345678901234","uptime":11652574,"numberofboots":19,"using":{"ftth":1}}}]`)
		case bbox.API_PREFIX + "/device/cpu":
			_, _ = io.WriteString(writer, `[{"device":{"cpu":{"time":{"idle":{"unexpected":"object"}},"process":"unexpected"}}}]`)
		case bbox.API_PREFIX + "/hosts":
			_, _ = io.WriteString(writer, `[{"hosts":{"list":[{"id":1,"active":1,"link":"Wifi 5"},{"id":2,"active":0,"link":"Ethernet"}]}}]`)
		default:
			_, _ = io.WriteString(writer, `[]`)
		}
	}))
	defer server.Close()

	client, err := bbox.NewClient(bbox.ClientConfig{
		BaseURL:        server.URL,
		Password:       "test-secret",
		RequestTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	var logs strings.Builder
	logger := zerolog.New(&logs).Level(zerolog.ErrorLevel)
	snapshot := NewCaptureFunc(client, "", 2, logger)(context.Background())
	if !snapshot.Up {
		t.Fatalf("valid endpoint responses with a malformed metric field should preserve endpoint health: %+v", snapshot)
	}
	summary := summarize(snapshot)
	if summary.ActiveClients == nil || *summary.ActiveClients != 1 || summary.WiFiClients == nil || *summary.WiFiClients != 1 {
		t.Fatalf("captured host counts are incorrect: %+v", summary)
	}
	var deviceInfo *bbox.MetricSample
	for index := range snapshot.Metrics {
		if snapshot.Metrics[index].Name == "bbox_device_info" {
			deviceInfo = &snapshot.Metrics[index]
			break
		}
	}

	if deviceInfo == nil {
		t.Fatal("snapshot is missing bbox_device_info")
	}
	for label, want := range map[string]string{
		"manufacturer":      "SAGEMCOM",
		"model":             "F@st 5688b",
		"model_class":       "router",
		"firmware":          "25.1.22",
		"profile":           "sagemcom-fast5688b-25.1.22",
		"api_version":       bbox.API_VERSION,
		"hardware_revision": "2",
		"serial_number":     "012345678901234",
	} {
		if got := deviceInfo.Labels[label]; got != want {
			t.Errorf("bbox_device_info label %q = %q, want %q", label, got, want)
		}
	}

	store := NewStore()
	store.Publish(snapshot)
	_, registry, err := NewCollector(store, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(
		response,
		httptest.NewRequest(http.MethodGet, "/metrics", nil),
	)
	if response.Code != http.StatusOK {
		t.Fatalf("/metrics returned %d, want %d", response.Code, http.StatusOK)
	}
	var deviceInfoLine string
	for _, line := range strings.Split(response.Body.String(), "\n") {
		if strings.HasPrefix(line, "bbox_device_info{") {
			deviceInfoLine = line
			break
		}
	}
	if deviceInfoLine == "" {
		t.Fatal("/metrics is missing bbox_device_info")
	}
	for _, expected := range []string{
		`manufacturer="SAGEMCOM"`,
		`firmware="25.1.22"`,
		`api_version="v1"`,
		`hardware_revision="2"`,
		`serial_number="012345678901234"`,
	} {
		if !strings.Contains(deviceInfoLine, expected) {
			t.Errorf("/metrics bbox_device_info is missing %q: %s", expected, deviceInfoLine)
		}
	}
	for _, expected := range []string{"\nbbox_device_uptime_seconds 1.1652574e+07\n", "\nbbox_device_number_of_boots 19\n"} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Errorf("/metrics is missing %q", strings.TrimSpace(expected))
		}
	}
	if len(snapshot.Warnings) != 2 {
		t.Fatalf("got %d normalization warnings, want 2: %v", len(snapshot.Warnings), snapshot.Warnings)
	}
	logOutput := logs.String()
	for _, expected := range []string{
		`"level":"error"`,
		`"field":"device_cpu.cpu.time.idle"`,
		`"reason":"has JSON type object; expected a number, numeric string, or boolean"`,
		`"field":"device_cpu.device.cpu.process"`,
		`"reason":"has JSON type string; expected an object"`,
		"Bbox response field could not be normalized",
	} {
		if !strings.Contains(logOutput, expected) {
			t.Errorf("log output missing %q: %s", expected, logOutput)
		}
	}
}

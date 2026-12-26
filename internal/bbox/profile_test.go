package bbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeSagemcomF5688bSamples(t *testing.T) {
	const sampleDir = "../../reference/samples/Sagemcom/F_st5688b/25.1.22"

	expectedEndpoints := make(map[string]string, len(METRIC_ENDPOINTS))
	for _, endpoint := range METRIC_ENDPOINTS {
		filename := strings.ReplaceAll(strings.TrimPrefix(endpoint.Path, "/"), "/", "-") + ".json"
		expectedEndpoints[filename] = endpoint.Name
	}

	files, err := os.ReadDir(sampleDir)
	if err != nil {
		t.Fatal(err)
	}

	capture := Capture{Responses: make(map[string]json.RawMessage, len(METRIC_ENDPOINTS))}
	for _, file := range files {
		if file.IsDir() || filepath.Ext(file.Name()) != ".json" {
			continue
		}
		endpoint, ok := expectedEndpoints[file.Name()]
		if !ok {
			t.Fatalf("sample %q does not match a metric endpoint", file.Name())
		}

		raw, err := os.ReadFile(filepath.Join(sampleDir, file.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("sample %q is not valid JSON: %v", file.Name(), err)
		}
		capture.Responses[endpoint] = raw
		delete(expectedEndpoints, file.Name())
	}
	if len(expectedEndpoints) != 0 {
		t.Fatalf("missing samples for endpoints: %v", expectedEndpoints)
	}

	identity, warnings := IdentifyDeviceWithWarnings(capture.Responses["device"])
	if len(warnings) != 0 {
		t.Fatalf("device sample produced warnings: %v", warnings)
	}
	selection, err := SelectProfile(identity, "")
	if err != nil {
		t.Fatal(err)
	}

	normalized := Normalize(capture, selection.Profile)
	if len(normalized.Warnings) != 0 {
		t.Fatalf("sample responses produced normalization warnings: %v", normalized.Warnings)
	}
	if err := ValidateMetricSamples(normalized.Metrics); err != nil {
		t.Fatalf("normalized samples are invalid: %v", err)
	}
	assertMetricValue(t, normalized.Metrics, "bbox_device_uptime_seconds", nil, 11972039)
	assertMetricValue(t, normalized.Metrics, "bbox_device_number_of_boots", nil, 19)
}

func TestDeviceFieldsHandleMissingAndMalformedValues(t *testing.T) {
	for _, tc := range []struct {
		name        string
		raw         json.RawMessage
		wantWarning string
	}{
		{"missing", json.RawMessage(`[{"device":{"running":{"version":"25.1.22"}}}]`), ""},
		{"malformed main", json.RawMessage(`[{"device":{"main":"invalid"}}]`), "device.device.main: has JSON type string; expected an object"},
		{"malformed version", json.RawMessage(`[{"device":{"main":{"version":{}}}}]`), "device.device.main.version: has JSON type object; expected a string, number, or boolean"},
		{"malformed serial", json.RawMessage(`[{"device":{"serialnumber":[]}}]`), "device.device.serialnumber: has JSON type array; expected a string, number, or boolean"},
		{"malformed revision", json.RawMessage(`[{"device":{"hwRevision":{}}}]`), "device.device.hwRevision: has JSON type object; expected a string, number, or boolean"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			identity, warnings := IdentifyDeviceWithWarnings(tc.raw)
			if identity.APIVersion != API_VERSION {
				t.Errorf("API version = %q, want %q", identity.APIVersion, API_VERSION)
			}
			if tc.wantWarning == "" {
				if len(warnings) != 0 {
					t.Fatalf("unexpected warnings: %v", warnings)
				}
			} else if len(warnings) != 1 || warnings[0] != tc.wantWarning {
				t.Fatalf("warnings = %v, want %q", warnings, tc.wantWarning)
			}
		})
	}

	capture := Capture{Responses: map[string]json.RawMessage{
		"device": json.RawMessage(`[{"device":{"uptime":"invalid"}}]`),
	}}
	normalized := Normalize(capture, SAGEMCOM_FAST5688B_25_1_22)
	assertMetricMissing(t, normalized.Metrics, "bbox_device_uptime_seconds", nil)
	if len(normalized.Warnings) != 1 || !strings.HasPrefix(normalized.Warnings[0], "device.uptime:") {
		t.Fatalf("expected uptime warning, got %v", normalized.Warnings)
	}
}

func TestNormalizeProcessesValidFieldsWhenAnotherFieldIsMalformed(t *testing.T) {
	capture := Capture{
		Responses: map[string]json.RawMessage{
			"device":            json.RawMessage(`[{"device":{"manufacturer":"Sagemcom","modelname":"F@st 5688b","modelclass":"router","firmwareversion":"25.1.22","status":"1","numberofboots":"12","using":{"ftth":1,"ipv4":"1","ipv6":"0"}}}]`),
			"device_cpu":        json.RawMessage(`[{"device":{"cpu":{"time":{"total":"bad","idle":"82"},"process":{"running":4},"temperature":{"main":"48.5"}}}}]`),
			"device_memory":     json.RawMessage(`[{"device":{"mem":{"total":"2048","free":512}}}]`),
			"dns_stats":         json.RawMessage(`[{"dns":{"nbqueries":"35","min":1,"max":"9","avg":"3.5"}}]`),
			"hosts":             json.RawMessage(`[{"hosts":{"list":[{"id":7,"hostname":"laptop","macaddress":"00:11:22:33:44:55","ipaddress":"192.168.1.12","link":"wifi","devicetype":"computer","active":"1","wireless":{"band":"5","txUsage":"15","rxUsage":"bad","rate":866}}]}}]`),
			"iptv":              json.RawMessage(`[{"iptv":[{"name":"News"}]}]`),
			"iptv_diags":        json.RawMessage(`[{"igmp":{"enable":"1","state":2},"iptv":{"multicast":{"state":"up"},"platform":{"state":"ready"}}}]`),
			"lan_stats":         json.RawMessage(`[{"lan":{"stats":{"rx":{"bytes":"100","packets":2},"tx":{"bytes":300,"packets":"4"},"port":[{"index":1,"rx":{"bandwidth":"5"},"tx":{"bytes":"20"}}]}}}]`),
			"services":          json.RawMessage(`[{"services":{"firewall":{"enable":"1"},"usb":{"samba":{"status":0}}}}]`),
			"wan_ip":            json.RawMessage(`[{"wan":{"internet":{"state":1},"interface":{"state":"2"}}}]`),
			"wan_ip_stats":      json.RawMessage(`[{"wan":{"ip":{"stats":{"rx":{"bytes":"1000","bandwidth":"12"},"tx":{"bytes":"2000","bandwidth":20}}}}}]`),
			"wan_ftth_stats":    json.RawMessage(`[{"wan":{"ftth":{"mode":"GPON","state":"up"}}}]`),
			"wan_diags":         json.RawMessage(`[{"diags":{"ping":[{"protocol":"icmp","min":1,"max":"2","average":1.5,"success":3,"error":"0","tries":3}]}}]`),
			"wireless_24_stats": json.RawMessage(`[{"wireless":{"ssid":{"id":1,"stats":{"tx":{"bytes":"25"},"rx":{"packets":9}}}}}]`),
		},
	}

	identity := IdentifyDevice(capture.Responses["device"])
	selection, err := SelectProfile(identity, "")
	if err != nil {
		t.Fatal(err)
	}
	normalized := Normalize(capture, selection.Profile)

	assertMetricValue(t, normalized.Metrics, "bbox_wan_transmitted_bytes", nil, 2000)
	assertMetricValue(t, normalized.Metrics, "bbox_wan_received_bandwidth_bits_per_second", nil, 12000)
	assertMetricValue(t, normalized.Metrics, "bbox_lan_connected_devices", nil, 1)
	assertMetricValue(t, normalized.Metrics, "bbox_device_cpu", map[string]string{"mode": "idle"}, 82)
	assertMetricValue(t, normalized.Metrics, "bbox_device_memory", map[string]string{"kind": "total"}, 2048)
	assertMetricValue(t, normalized.Metrics, "bbox_dns_average", nil, 3.5)
	assertMetricValue(t, normalized.Metrics, "bbox_host_wireless_transmitted_usage", map[string]string{
		"id": "7", "hostname": "laptop", "macaddress": "00:11:22:33:44:55", "band": "5",
	}, 15)
	assertMetricMissing(t, normalized.Metrics, "bbox_device_cpu", map[string]string{"mode": "total"})
	assertMetricMissing(t, normalized.Metrics, "bbox_host_wireless_received_usage", map[string]string{
		"id": "7", "hostname": "laptop", "macaddress": "00:11:22:33:44:55", "band": "5",
	})
	if len(normalized.Warnings) == 0 {
		t.Fatal("expected malformed fields to be reported as warnings")
	}
	if err := ValidateMetricSamples(normalized.Metrics); err != nil {
		t.Fatalf("normalized samples are invalid: %v", err)
	}
}

func TestNormalizeHostsListAvailability(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{`[{"hosts":{"list":[]}}]`, true},
		{`[{"hosts":{}}]`, false},
		{`[{"hosts":{"list":"invalid"}}]`, false},
	} {
		got := Normalize(Capture{Responses: map[string]json.RawMessage{"hosts": json.RawMessage(tc.raw)}}, SAGEMCOM_FAST5688B_25_1_22)
		if got.HostsListAvailable != tc.want {
			t.Errorf("hosts list %s: available = %t, want %t", tc.raw, got.HostsListAvailable, tc.want)
		}
	}
}

func TestProfileFieldOverrideSupportsVersionSpecificResponsePaths(t *testing.T) {
	profile := SAGEMCOM_FAST5688B_25_1_22
	profile.FieldOverrides = map[string][]string{
		"wan_ip_stats.wan.ip.stats.tx.bytes": {"wan.ip.stats.tx.totalBytes"},
	}
	capture := Capture{Responses: map[string]json.RawMessage{
		"wan_ip_stats": json.RawMessage(`[{"wan":{"ip":{"stats":{"tx":{"totalBytes":"4096"}}}}}]`),
	}}

	normalized := Normalize(capture, profile)
	assertMetricValue(t, normalized.Metrics, "bbox_wan_transmitted_bytes", nil, 4096)
}

func TestIdentifyDeviceReportsUnexpectedIdentityFieldType(t *testing.T) {
	raw := json.RawMessage(`[{"device":{"manufacturer":"Sagemcom","modelname":{"value":"F@st 5688b"},"firmwareversion":"25.1.22"}}]`)

	identity, warnings := IdentifyDeviceWithWarnings(raw)
	if identity.Model != "" {
		t.Fatalf("model = %q, want empty for unsupported field type", identity.Model)
	}
	if len(warnings) != 1 || warnings[0] != "device.device.modelname: has JSON type object; expected a string, number, or boolean" {
		t.Fatalf("unexpected identity warnings: %v", warnings)
	}
}

func TestNormalizeReportsUnexpectedStringFieldType(t *testing.T) {
	capture := Capture{Responses: map[string]json.RawMessage{
		"hosts": json.RawMessage(`[{"hosts":{"list":[{"hostname":{"value":"router-client"},"active":1}]}}]`),
	}}

	normalized := Normalize(capture, SAGEMCOM_FAST5688B_25_1_22)
	for _, warning := range normalized.Warnings {
		if warning == "hosts.list[0].hostname: has JSON type object; expected a string, number, or boolean" {
			return
		}
	}
	t.Fatalf("expected explicit hostname type warning, got %v", normalized.Warnings)
}

func TestNormalizeReportsUnexpectedContainerType(t *testing.T) {
	capture := Capture{Responses: map[string]json.RawMessage{
		"device_cpu": json.RawMessage(`[{"device":{"cpu":{"time":"unavailable"}}}]`),
	}}

	normalized := Normalize(capture, SAGEMCOM_FAST5688B_25_1_22)
	for _, warning := range normalized.Warnings {
		if warning == "device_cpu.device.cpu.time: has JSON type string; expected an object" {
			return
		}
	}
	t.Fatalf("expected explicit CPU time container warning, got %v", normalized.Warnings)
}

func TestIdentifyDeviceUsesMainVersionForFirmwareAndAPIPathVersion(t *testing.T) {
	raw := json.RawMessage(`[{"device":{"modelname":"F@st5688b","modelclass":"F5688b-v2-osin","main":{"version":"25.1.22"},"reco":{"version":"25.1.22"},"running":{"version":"25.1.23"},"firmwareversion":"25.1.24","spl":{"version":"3.6.2"},"ldr1":{"version":"4.4.20"},"ldr2":{"version":"4.4.20"}}}]`)

	identity, warnings := IdentifyDeviceWithWarnings(raw)
	if identity.Firmware != "25.1.22" || identity.APIVersion != API_VERSION || len(warnings) != 0 {
		t.Fatalf("firmware = %q, API version = %q, warnings = %v", identity.Firmware, identity.APIVersion, warnings)
	}
	if _, err := SelectProfile(identity, ""); err != nil {
		t.Fatal(err)
	}

	withoutMain := json.RawMessage(`[{"device":{"modelname":"F@st5688b","running":{"version":"25.1.23"},"firmwareversion":"25.1.24","ldr1":{"version":"4.4.20"}}}]`)
	if firmware := IdentifyDevice(withoutMain).Firmware; firmware != "" {
		t.Fatalf("firmware = %q, want empty without main.version", firmware)
	}
}

func TestNormalizeDoesNotTreatEcoModeAsRadioBand(t *testing.T) {
	capture := Capture{Responses: map[string]json.RawMessage{
		"wireless": json.RawMessage(`[{"wireless":{"radio":{"5":{"enable":0,"state":1,"ecoMode":{"enable":1,"state":"Idle"}}}}}]`),
	}}

	normalized := Normalize(capture, SAGEMCOM_FAST5688B_25_1_22)
	assertMetricValue(t, normalized.Metrics, "bbox_wireless_radio_enable", map[string]string{"band": "5"}, 0)
	assertMetricMissing(t, normalized.Metrics, "bbox_wireless_radio_enable", map[string]string{"band": "5_ecoMode"})
	if len(normalized.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", normalized.Warnings)
	}
}

func TestSelectProfileRejectsUnknownModelAndUnknownOverride(t *testing.T) {
	if _, err := SelectProfile(DeviceIdentity{Model: "Unknown Router"}, ""); err == nil {
		t.Fatal("expected unsupported model error")
	}
	if _, err := SelectProfile(DeviceIdentity{}, "missing-profile"); err == nil {
		t.Fatal("expected unknown profile override error")
	}
}

func TestSelectProfileFirmwareFallback(t *testing.T) {
	original := PROFILE_REGISTRY
	PROFILE_REGISTRY = []Profile{
		{ID: "older", Manufacturer: "Sagemcom", ModelAliases: []string{"F@st5688b"}, FirmwareVersions: []string{"25.1.22", "25.2.9"}},
		{ID: "newer", Manufacturer: "Sagemcom", ModelAliases: []string{"F@st5688b"}, FirmwareVersions: []string{"25.2.10"}},
	}
	t.Cleanup(func() { PROFILE_REGISTRY = original })

	for _, tc := range []struct {
		name, model, firmware, override, profile, matched string
		status                                            ProfileSelectionStatus
		wantErr                                           bool
	}{
		{"exact", "F@st5688b", "25.1.22", "", "older", "25.1.22", PROFILE_EXACT, false},
		{"numeric ordering", "F@st5688b", "25.2.11", "", "newer", "25.2.10", PROFILE_FALLBACK, false},
		{"between profiles", "F@st5688b", "25.2.9.1", "", "older", "25.2.9", PROFILE_FALLBACK, false},
		{"too old", "F@st5688b", "24.9.99", "", "", "", PROFILE_UNSUPPORTED, true},
		{"malformed", "F@st5688b", "25.4-beta", "", "", "", PROFILE_UNSUPPORTED, true},
		{"missing ambiguous", "F@st5688b", "", "", "", "", PROFILE_UNSUPPORTED, true},
		{"unknown model", "other", "25.4.20", "", "", "", PROFILE_UNSUPPORTED, true},
		{"override", "other", "invalid", "older", "older", "", PROFILE_OVERRIDE, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selection, err := SelectProfile(DeviceIdentity{Model: tc.model, Firmware: tc.firmware}, tc.override)
			if (err != nil) != tc.wantErr || selection.Status != tc.status || selection.Profile.ID != tc.profile || selection.MatchedFirmware != tc.matched {
				t.Fatalf("selection = %+v, error = %v", selection, err)
			}
		})
	}
	PROFILE_REGISTRY = PROFILE_REGISTRY[:1]
	selection, err := SelectProfile(DeviceIdentity{Model: "F@st5688b"}, "")
	if err != nil || selection.Status != PROFILE_FIRMWARE_UNKNOWN || selection.Profile.ID != "older" {
		t.Fatalf("missing firmware selection = %+v, error = %v", selection, err)
	}
	identity, _ := IdentifyDeviceWithWarnings(json.RawMessage(`[{"device":{"modelname":"F@st5688b","main":{"version":{}}}}]`))
	selection, err = SelectProfile(identity, "")
	if err == nil || selection.Status != PROFILE_UNSUPPORTED {
		t.Fatalf("malformed firmware selection = %+v, error = %v", selection, err)
	}
	PROFILE_REGISTRY = append(PROFILE_REGISTRY,
		Profile{ID: "duplicate", Manufacturer: "Sagemcom", ModelAliases: []string{"F@st5688b"}, FirmwareVersions: []string{"25.1.22"}},
		Profile{ID: "latest", Manufacturer: "Sagemcom", ModelAliases: []string{"F@st5688b"}, FirmwareVersions: []string{"25.4.0"}},
	)
	for _, firmware := range []string{"25.1.22", "25.1.23"} {
		selection, err = SelectProfile(DeviceIdentity{Model: "F@st5688b", Firmware: firmware}, "")
		if err == nil || selection.Status != PROFILE_UNSUPPORTED {
			t.Errorf("ambiguous firmware %s: selection = %+v, error = %v", firmware, selection, err)
		}
	}
	selection, err = SelectProfile(DeviceIdentity{Model: "F@st5688b", Firmware: "25.4.20"}, "")
	if err != nil || selection.Status != PROFILE_FALLBACK || selection.Profile.ID != "latest" {
		t.Errorf("newer unambiguous selection = %+v, error = %v", selection, err)
	}
}

func assertMetricValue(t *testing.T, samples []MetricSample, name string, labels map[string]string, expected float64) {
	t.Helper()
	for _, sample := range samples {
		if sample.Name != name || !sameLabels(sample.Labels, labels) {
			continue
		}
		if sample.Value != expected {
			t.Fatalf("%s labels %v = %v, want %v", name, labels, sample.Value, expected)
		}
		return
	}
	t.Fatalf("metric %s with labels %v not found", name, labels)
}

func assertMetricMissing(t *testing.T, samples []MetricSample, name string, labels map[string]string) {
	t.Helper()
	for _, sample := range samples {
		if sample.Name == name && sameLabels(sample.Labels, labels) {
			t.Fatalf("unexpected metric %s with labels %v", name, labels)
		}
	}
}

func sameLabels(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}

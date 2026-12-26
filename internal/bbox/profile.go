package bbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/samber/lo"
)

type MetricKind string

const (
	METRIC_GAUGE   MetricKind = "gauge"
	METRIC_COUNTER MetricKind = "counter"
)

type MetricDefinition struct {
	Name   string     `json:"name"`
	Help   string     `json:"help"`
	Labels []string   `json:"labels"`
	Kind   MetricKind `json:"kind"`
}

type MetricSample struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels,omitempty"`
	Value  float64           `json:"value"`
}

type DeviceIdentity struct {
	Manufacturer     string `json:"manufacturer,omitempty"`
	Model            string `json:"model,omitempty"`
	ModelClass       string `json:"model_class,omitempty"`
	Firmware         string `json:"firmware,omitempty"`
	APIVersion       string `json:"api_version,omitempty"`
	HardwareRevision string `json:"hardware_revision,omitempty"`
	SerialNumber     string `json:"serial_number,omitempty"`
	firmwareInvalid  bool
}

type ProfileSelectionStatus string

const (
	PROFILE_EXACT            ProfileSelectionStatus = "exact"
	PROFILE_FALLBACK         ProfileSelectionStatus = "fallback"
	PROFILE_OVERRIDE         ProfileSelectionStatus = "override"
	PROFILE_FIRMWARE_UNKNOWN ProfileSelectionStatus = "firmware_unknown"
	PROFILE_UNSUPPORTED      ProfileSelectionStatus = "unsupported"
)

type Profile struct {
	ID               string              `json:"id"`
	Manufacturer     string              `json:"manufacturer"`
	ModelAliases     []string            `json:"model_aliases"`
	FirmwareVersions []string            `json:"firmware_versions"`
	FieldOverrides   map[string][]string `json:"-"`
}

type ProfileSelection struct {
	Profile         Profile
	Status          ProfileSelectionStatus
	MatchedFirmware string
}

type NormalizedMetrics struct {
	Identity           DeviceIdentity `json:"device"`
	Profile            string         `json:"profile"`
	Metrics            []MetricSample `json:"metrics"`
	Warnings           []string       `json:"warnings,omitempty"`
	HostsListAvailable bool           `json:"-"`
}

var SAGEMCOM_FAST5688B_25_1_22 = Profile{
	ID:               "sagemcom-fast5688b-25.1.22",
	Manufacturer:     "Sagemcom",
	ModelAliases:     []string{"F@st5688b", "FAST5688B", "Fast 5688b"},
	FirmwareVersions: []string{"25.1.22"},
	FieldOverrides: map[string][]string{
		"device.device.model":    {"device.modelname", "device.model_name", "device.model"},
		"device.device.class":    {"device.modelclass", "device.model_class"},
		"device.device.firmware": {"device.firmwareversion", "device.firmware_version", "device.softwareversion", "device.software_version", "device.version"},
	},
}

var METRIC_DEFINITIONS = []MetricDefinition{
	gauge("bbox_up", "Whether every Bbox metrics endpoint succeeded."),
	gauge("bbox_endpoint_up", "Whether the last scrape of a Bbox endpoint succeeded.", "endpoint"),
	gauge("bbox_exporter_collect_duration_seconds", "Duration of the last Bbox metrics collection."),
	gauge("bbox_exporter_last_collect_timestamp_seconds", "Unix timestamp of the last completed Bbox metrics collection."),
	gauge("bbox_iptv_channel", "IPTV channel information with value always set to 1.", "channel"),
	gauge("bbox_iptv_igmp_enable", "IPTV IGMP enablement state."),
	gauge("bbox_iptv_igmp_state", "IPTV IGMP state."),
	gauge("bbox_iptv_diagnostics_info", "IPTV diagnostic information with value always set to 1.", "multicast_state", "platform_state"),
	gauge("bbox_wan_ftth_state", "Current Bbox FTTH usage state."),
	gauge("bbox_wan_ftth_info", "WAN FTTH information with value always set to 1.", "mode", "state"),
	gauge("bbox_wan_internet_state", "Current WAN internet state reported by the Bbox."),
	gauge("bbox_wan_interface_state", "Current WAN interface state reported by the Bbox."),
	gauge("bbox_wan_transmitted_bytes", "Total WAN bytes transmitted by the Bbox."),
	gauge("bbox_wan_transmitted_packets", "Total WAN packets transmitted by the Bbox."),
	gauge("bbox_wan_transmitted_packets_errors", "Total WAN packet errors while transmitting."),
	gauge("bbox_wan_transmitted_packets_discards", "Total WAN packet discards while transmitting."),
	gauge("bbox_wan_transmitted_line_occupation", "Current transmitted WAN line occupation reported by the Bbox."),
	gauge("bbox_wan_transmitted_bandwidth_bits_per_second", "Current transmitted WAN bandwidth reported by the Bbox."),
	gauge("bbox_wan_transmitted_bandwidth_max_bits_per_second", "Maximum transmitted WAN bandwidth reported by the Bbox."),
	gauge("bbox_wan_received_bytes", "Total WAN bytes received by the Bbox."),
	gauge("bbox_wan_received_packets", "Total WAN packets received by the Bbox."),
	gauge("bbox_wan_received_packets_errors", "Total WAN packet errors while receiving."),
	gauge("bbox_wan_received_packets_discards", "Total WAN packet discards while receiving."),
	gauge("bbox_wan_received_line_occupation", "Current received WAN line occupation reported by the Bbox."),
	gauge("bbox_wan_received_bandwidth_bits_per_second", "Current received WAN bandwidth reported by the Bbox."),
	gauge("bbox_wan_received_bandwidth_max_bits_per_second", "Maximum received WAN bandwidth reported by the Bbox."),
	gauge("bbox_wan_diagnostics_min", "Minimum WAN diagnostic latency by diagnostic type.", "type", "protocol", "index"),
	gauge("bbox_wan_diagnostics_max", "Maximum WAN diagnostic latency by diagnostic type.", "type", "protocol", "index"),
	gauge("bbox_wan_diagnostics_avg", "Average WAN diagnostic latency by diagnostic type.", "type", "protocol", "index"),
	gauge("bbox_wan_diagnostics_success", "Successful WAN diagnostic tries by diagnostic type.", "type", "protocol", "index"),
	gauge("bbox_wan_diagnostics_error", "Failed WAN diagnostic tries by diagnostic type.", "type", "protocol", "index"),
	gauge("bbox_wan_diagnostics_tries", "Total WAN diagnostic tries by diagnostic type.", "type", "protocol", "index"),
	gauge("bbox_lan_connected_devices", "Number of active devices reported by the Bbox."),
	gauge("bbox_lan_transmitted_bytes", "Total LAN bytes transmitted by the Bbox."),
	gauge("bbox_lan_transmitted_packets", "Total LAN packets transmitted by the Bbox."),
	gauge("bbox_lan_transmitted_packets_errors", "Total LAN packet errors while transmitting."),
	gauge("bbox_lan_transmitted_packets_discards", "Total LAN packet discards while transmitting."),
	gauge("bbox_lan_received_bytes", "Total LAN bytes received by the Bbox."),
	gauge("bbox_lan_received_packets", "Total LAN packets received by the Bbox."),
	gauge("bbox_lan_received_packets_errors", "Total LAN packet errors while receiving."),
	gauge("bbox_lan_received_packets_discards", "Total LAN packet discards while receiving."),
	gauge("bbox_lan_port_transmitted_bytes", "Total LAN bytes transmitted by a Bbox switch port.", "port"),
	gauge("bbox_lan_port_transmitted_packets", "Total LAN packets transmitted by a Bbox switch port.", "port"),
	gauge("bbox_lan_port_transmitted_bandwidth_bits_per_second", "Current transmitted bandwidth reported for a Bbox switch port.", "port"),
	gauge("bbox_lan_port_received_bytes", "Total LAN bytes received by a Bbox switch port.", "port"),
	gauge("bbox_lan_port_received_packets", "Total LAN packets received by a Bbox switch port.", "port"),
	gauge("bbox_lan_port_received_bandwidth_bits_per_second", "Current received bandwidth reported for a Bbox switch port.", "port"),
	gauge("bbox_host_info", "Known Bbox host information with value always set to 1.", "id", "hostname", "macaddress", "ipaddress", "link", "devicetype"),
	gauge("bbox_host_active", "Whether a known Bbox host is currently active.", "id", "hostname", "macaddress", "ipaddress", "link", "devicetype"),
	gauge("bbox_host_wireless_transmitted_usage", "Wireless transmitted usage reported for a Bbox host.", "id", "hostname", "macaddress", "band"),
	gauge("bbox_host_wireless_received_usage", "Wireless received usage reported for a Bbox host.", "id", "hostname", "macaddress", "band"),
	gauge("bbox_host_wireless_estimated_rate", "Wireless estimated rate reported for a Bbox host.", "id", "hostname", "macaddress", "band"),
	gauge("bbox_host_wireless_rssi", "Wireless RSSI reported for a Bbox host.", "id", "hostname", "macaddress", "band"),
	gauge("bbox_host_wireless_mcs", "Wireless MCS reported for a Bbox host.", "id", "hostname", "macaddress", "band"),
	gauge("bbox_host_wireless_rate", "Wireless rate reported for a Bbox host.", "id", "hostname", "macaddress", "band"),
	gauge("bbox_device_model_name", "Bbox model information with value always set to 1.", "model_name", "model_class"),
	gauge("bbox_device_info", "Bbox device, firmware, profile, and API version information with value always set to 1.", "manufacturer", "model", "model_class", "firmware", "profile", "profile_selection_status", "api_version", "hardware_revision", "serial_number"),
	gauge("bbox_device_fai_usage", "Bbox access technology usage state.", "technology"),
	gauge("bbox_device_status", "Current Bbox device status."),
	gauge("bbox_device_number_of_boots", "Total number of Bbox device boots."),
	gauge("bbox_device_uptime_seconds", "Bbox device uptime in seconds."),
	gauge("bbox_device_temperature", "Bbox device temperature by sensor.", "sensor"),
	gauge("bbox_device_memory", "Bbox device memory by kind.", "kind"),
	gauge("bbox_device_cpu", "Bbox device CPU time by mode.", "mode"),
	gauge("bbox_device_process", "Bbox device process count by state.", "state"),
	gauge("bbox_wireless_transmitted_bytes", "Total wireless bytes transmitted by the Bbox.", "band", "ssid"),
	gauge("bbox_wireless_transmitted_packets", "Total wireless packets transmitted by the Bbox.", "band", "ssid"),
	gauge("bbox_wireless_transmitted_packets_errors", "Total wireless packet errors while transmitting.", "band", "ssid"),
	gauge("bbox_wireless_transmitted_packets_discards", "Total wireless packet discards while transmitting.", "band", "ssid"),
	gauge("bbox_wireless_received_bytes", "Total wireless bytes received by the Bbox.", "band", "ssid"),
	gauge("bbox_wireless_received_packets", "Total wireless packets received by the Bbox.", "band", "ssid"),
	gauge("bbox_wireless_received_packets_errors", "Total wireless packet errors while receiving.", "band", "ssid"),
	gauge("bbox_wireless_received_packets_discards", "Total wireless packet discards while receiving.", "band", "ssid"),
	gauge("bbox_wireless_radio_enable", "Wireless radio enablement state by band.", "band"),
	gauge("bbox_wireless_radio_state", "Wireless radio state by band.", "band"),
	gauge("bbox_wireless_radio_channel", "Configured wireless radio channel by band.", "band"),
	gauge("bbox_wireless_radio_current_channel", "Current wireless radio channel by band.", "band"),
	gauge("bbox_wireless_radio_current_bandwidth", "Current wireless radio bandwidth by band.", "band"),
	gauge("bbox_wireless_ssid_enable", "Wireless SSID enablement state by band.", "band"),
	gauge("bbox_wireless_ssid_hidden", "Wireless SSID hidden state by band.", "band"),
	gauge("bbox_wireless_wps_enable", "Wireless WPS enablement state by band.", "band"),
	gauge("bbox_wireless_wps_available", "Wireless WPS availability by band.", "band"),
	gauge("bbox_wireless_scheduler_enable", "Wireless scheduler enablement state by band.", "band"),
	gauge("bbox_dns_number_of_queries", "Total number of DNS queries reported by the Bbox."),
	gauge("bbox_dns_min", "Minimum DNS response time reported by the Bbox."),
	gauge("bbox_dns_max", "Maximum DNS response time reported by the Bbox."),
	gauge("bbox_dns_average", "Average DNS response time reported by the Bbox."),
	gauge("bbox_service_status", "Current Bbox service status or enablement value.", "service"),
	counter("bbox_exporter_collect_errors_total", "Total number of Bbox metrics collections with errors."),
}

var METRIC_DEFINITION_BY_NAME = buildMetricDefinitionMap()

func gauge(name, help string, labels ...string) MetricDefinition {
	return MetricDefinition{Name: name, Help: help, Labels: labels, Kind: METRIC_GAUGE}
}

func counter(name, help string) MetricDefinition {
	return MetricDefinition{Name: name, Help: help, Kind: METRIC_COUNTER}
}

func buildMetricDefinitionMap() map[string]MetricDefinition {
	definitions := make(map[string]MetricDefinition, len(METRIC_DEFINITIONS))
	for _, definition := range METRIC_DEFINITIONS {
		definitions[definition.Name] = definition
	}
	return definitions
}

var PROFILE_REGISTRY = []Profile{SAGEMCOM_FAST5688B_25_1_22}

func IdentifyDevice(raw json.RawMessage) DeviceIdentity {
	identity, _ := IdentifyDeviceWithWarnings(raw)
	return identity
}

func IdentifyDeviceWithWarnings(raw json.RawMessage) (DeviceIdentity, []string) {
	root, err := decodeValue(raw)
	if err != nil {
		return DeviceIdentity{}, []string{"device: invalid response JSON"}
	}
	record := firstRecord(root)
	deviceValue := field(record, "device")
	device := objectValue(deviceValue)
	if deviceValue != nil && device == nil {
		return DeviceIdentity{}, []string{
			"device.device: has JSON type " + jsonValueType(deviceValue) + "; expected an object",
		}
	}
	warnings := make([]string, 0)
	firmware, firmwareInvalid := firmwareValue(device, &warnings)
	identity := DeviceIdentity{
		Manufacturer:     identityStringValue(record, device, &warnings, "manufacturer", "manufacturername", "manufacturer_name", "manufacturerName"),
		Model:            identityStringValue(record, device, &warnings, "modelname", "modelName", "model_name", "model"),
		ModelClass:       identityStringValue(record, device, &warnings, "modelclass", "modelClass", "model_class"),
		Firmware:         firmware,
		APIVersion:       API_VERSION,
		HardwareRevision: identityStringValue(nil, device, &warnings, "hwRevision"),
		SerialNumber:     identityStringValue(nil, device, &warnings, "serialnumber"),
		firmwareInvalid:  firmwareInvalid,
	}
	return identity, warnings
}

func firmwareValue(device map[string]any, warnings *[]string) (string, bool) {
	mainValue := field(device, "main")
	if mainValue == nil {
		return "", false
	}
	main := objectValue(mainValue)
	if main == nil {
		*warnings = append(*warnings, "device.device.main: has JSON type "+jsonValueType(mainValue)+"; expected an object")
		return "", true
	}
	version := field(main, "version")
	if version == nil {
		return "", false
	}
	if !isStringScalar(version) {
		*warnings = append(*warnings, "device.device.main.version: "+stringValueProblem(version))
		return "", true
	}
	return stringValue(version), false
}

func identityStringValue(record any, device map[string]any, warnings *[]string, keys ...string) string {
	for _, key := range keys {
		value := field(device, key)
		if value == nil {
			continue
		}
		if !isStringScalar(value) {
			*warnings = append(*warnings, "device.device."+key+": "+stringValueProblem(value))
			return ""
		}
		return stringValue(value)
	}
	for _, key := range keys {
		value, path, found := findNestedField(record, key, "device")
		if !found {
			continue
		}
		if !isStringScalar(value) {
			*warnings = append(*warnings, path+": "+stringValueProblem(value))
			return ""
		}
		return stringValue(value)
	}
	return ""
}

func findNestedField(value any, key, path string) (any, string, bool) {
	switch typed := value.(type) {
	case map[string]any:
		if nested, ok := typed[key]; ok && nested != nil {
			return nested, path + "." + key, true
		}
		keys := make([]string, 0, len(typed))
		for nestedKey := range typed {
			keys = append(keys, nestedKey)
		}
		sort.Strings(keys)
		for _, nestedKey := range keys {
			if nested, nestedPath, found := findNestedField(typed[nestedKey], key, path+"."+nestedKey); found {
				return nested, nestedPath, true
			}
		}
	case []any:
		for index, nested := range typed {
			if found, nestedPath, ok := findNestedField(nested, key, fmt.Sprintf("%s[%d]", path, index)); ok {
				return found, nestedPath, true
			}
		}
	}
	return nil, "", false
}

func SelectProfile(identity DeviceIdentity, override string) (ProfileSelection, error) {
	unsupported := ProfileSelection{Status: PROFILE_UNSUPPORTED}
	if override != "" {
		for _, profile := range PROFILE_REGISTRY {
			if profile.ID == override {
				return ProfileSelection{Profile: profile, Status: PROFILE_OVERRIDE}, nil
			}
		}
		return unsupported, fmt.Errorf("unknown Bbox profile %q", override)
	}
	var candidates []Profile
	for _, profile := range PROFILE_REGISTRY {
		if profile.matchesModel(identity) {
			candidates = append(candidates, profile)
		}
	}
	if len(candidates) == 0 {
		return unsupported, fmt.Errorf("unsupported Bbox model %q (class %q, firmware %q)", identity.Model, identity.ModelClass, identity.Firmware)
	}
	if identity.firmwareInvalid {
		return unsupported, fmt.Errorf("invalid firmware metadata for Bbox model %q", identity.Model)
	}
	firmware := strings.TrimSpace(identity.Firmware)
	if firmware == "" {
		if len(candidates) == 1 {
			return ProfileSelection{Profile: candidates[0], Status: PROFILE_FIRMWARE_UNKNOWN}, nil
		}
		return unsupported, fmt.Errorf("firmware missing for Bbox model %q with multiple matching profiles", identity.Model)
	}
	var exact ProfileSelection
	for _, profile := range candidates {
		if containsFold(profile.FirmwareVersions, firmware) {
			if exact.Profile.ID != "" && exact.Profile.ID != profile.ID {
				return unsupported, fmt.Errorf("ambiguous Bbox profiles %q and %q for firmware %q", exact.Profile.ID, profile.ID, firmware)
			}
			exact = ProfileSelection{Profile: profile, Status: PROFILE_EXACT, MatchedFirmware: firmware}
		}
	}
	if exact.Status == PROFILE_EXACT {
		return exact, nil
	}
	version, err := parseFirmwareVersion(firmware)
	if err != nil {
		return unsupported, fmt.Errorf("unrecognized Bbox firmware %q: %w", firmware, err)
	}
	var best ProfileSelection
	var bestVersion []uint64
	var ambiguousProfile string
	for _, profile := range candidates {
		for _, knownFirmware := range profile.FirmwareVersions {
			knownVersion, err := parseFirmwareVersion(knownFirmware)
			if err != nil {
				return unsupported, fmt.Errorf("invalid firmware %q in profile %q: %w", knownFirmware, profile.ID, err)
			}
			if compareFirmwareVersions(knownVersion, version) > 0 {
				continue
			}
			if bestVersion != nil && compareFirmwareVersions(knownVersion, bestVersion) == 0 && best.Profile.ID != profile.ID {
				ambiguousProfile = profile.ID
			}
			if bestVersion == nil || compareFirmwareVersions(knownVersion, bestVersion) > 0 {
				best = ProfileSelection{Profile: profile, Status: PROFILE_FALLBACK, MatchedFirmware: knownFirmware}
				bestVersion = knownVersion
				ambiguousProfile = ""
			}
		}
	}
	if bestVersion == nil {
		return unsupported, fmt.Errorf("no Bbox profile for model %q at or before firmware %q", identity.Model, firmware)
	}
	if ambiguousProfile != "" {
		return unsupported, fmt.Errorf("ambiguous Bbox profiles %q and %q for firmware %q", best.Profile.ID, ambiguousProfile, firmware)
	}
	return best, nil
}

func (p Profile) matchesModel(identity DeviceIdentity) bool {
	if identity.Manufacturer != "" && !strings.Contains(strings.ToLower(identity.Manufacturer), strings.ToLower(p.Manufacturer)) {
		return false
	}
	model := strings.ToUpper(strings.NewReplacer("@", "A", " ", "", "-", "").Replace(identity.Model + identity.ModelClass))
	for _, alias := range p.ModelAliases {
		candidate := strings.ToUpper(strings.NewReplacer("@", "A", " ", "", "-", "").Replace(alias))
		if strings.Contains(model, candidate) {
			return true
		}
	}
	return false
}

func parseFirmwareVersion(value string) ([]uint64, error) {
	parts := strings.Split(value, ".")
	version := make([]uint64, len(parts))
	for i, part := range parts {
		if part == "" || strings.Trim(part, "0123456789") != "" {
			return nil, fmt.Errorf("expected dot-separated numeric components")
		}
		number, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid numeric component %q: %w", part, err)
		}
		version[i] = number
	}
	return version, nil
}

func compareFirmwareVersions(a, b []uint64) int {
	for i := 0; i < len(a) || i < len(b); i++ {
		var left, right uint64
		if i < len(a) {
			left = a[i]
		}
		if i < len(b) {
			right = b[i]
		}
		if left < right {
			return -1
		}
		if left > right {
			return 1
		}
	}
	return 0
}

func containsFold(values []string, wanted string) bool {
	for _, value := range values {
		if strings.EqualFold(value, strings.TrimSpace(wanted)) {
			return true
		}
	}
	return false
}

func Normalize(capture Capture, profile Profile) NormalizedMetrics {
	normalizer := &metricNormalizer{
		profile: profile,
		raw:     capture.Responses,
		samples: make(map[string]MetricSample),
	}
	identity := DeviceIdentity{}
	if raw, ok := capture.Responses["device"]; ok {
		identity = IdentifyDevice(raw)
	}
	normalizer.identity = identity

	normalizer.iptv()
	normalizer.wan()
	normalizer.lan()
	normalizer.hosts()
	normalizer.device()
	normalizer.wireless()
	normalizer.dns()
	normalizer.services()

	keys := make([]string, 0, len(normalizer.samples))
	for key := range normalizer.samples {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	samples := make([]MetricSample, 0, len(keys))
	for _, key := range keys {
		samples = append(samples, normalizer.samples[key])
	}
	sort.Strings(normalizer.warnings)
	return NormalizedMetrics{
		Identity:           identity,
		Profile:            profile.ID,
		Metrics:            samples,
		Warnings:           normalizer.warnings,
		HostsListAvailable: normalizer.hostsListAvailable,
	}
}

type metricNormalizer struct {
	profile            Profile
	identity           DeviceIdentity
	raw                map[string]json.RawMessage
	decoded            map[string]any
	samples            map[string]MetricSample
	warnings           []string
	hostsListAvailable bool
}

func (n *metricNormalizer) value(endpoint string, path ...string) any {
	root, ok := n.root(endpoint)
	if !ok {
		return nil
	}
	record := firstRecord(root)
	overrideKey := endpoint + "." + strings.Join(path, ".")
	for _, alternative := range n.profile.FieldOverrides[overrideKey] {
		if value := lookupDotted(record, strings.Split(alternative, ".")); value != nil {
			return value
		}
	}
	return lookupDotted(record, path)
}

func (n *metricNormalizer) root(endpoint string) (any, bool) {
	raw, ok := n.raw[endpoint]
	if !ok {
		return nil, false
	}
	if n.decoded == nil {
		n.decoded = make(map[string]any, len(n.raw))
	}
	if decoded, exists := n.decoded[endpoint]; exists {
		return decoded, true
	}
	value, err := decodeValue(raw)
	if err != nil {
		n.warn(endpoint, "invalid response JSON")
		return nil, false
	}
	switch typed := value.(type) {
	case map[string]any:
	case []any:
		if len(typed) > 0 && objectValue(typed[0]) == nil {
			n.warn(endpoint, fmt.Sprintf("record at index 0 has JSON type %s; expected an object", jsonValueType(typed[0])))
		}
	default:
		n.warn(endpoint, fmt.Sprintf("response has JSON type %s; expected an object or array of objects", jsonValueType(value)))
	}
	n.decoded[endpoint] = value
	return value, true
}

func (n *metricNormalizer) number(endpoint string, path ...string) (float64, bool) {
	value := n.value(endpoint, path...)
	number, ok := numericValue(value)
	if !ok && value != nil {
		n.warn(endpoint, fmt.Sprintf("field %s %s", strings.Join(path, "."), numericValueProblem(value)))
	}
	return number, ok
}

func (n *metricNormalizer) addNumber(name string, value any, labels map[string]string, fieldName string) {
	number, ok := numericValue(value)
	if !ok {
		if value != nil {
			n.warn(fieldName, numericValueProblem(value))
		}
		return
	}
	n.add(name, number, labels)
}

func (n *metricNormalizer) stringField(fieldName string, value any) string {
	if value == nil {
		return ""
	}
	if !isStringScalar(value) {
		n.warn(fieldName, stringValueProblem(value))
		return ""
	}
	return stringValue(value)
}

func (n *metricNormalizer) objectField(fieldName string, value any) map[string]any {
	if value == nil {
		return nil
	}
	object, ok := value.(map[string]any)
	if !ok {
		n.warn(fieldName, fmt.Sprintf("has JSON type %s; expected an object", jsonValueType(value)))
	}
	return object
}

func (n *metricNormalizer) arrayField(fieldName string, value any) []any {
	if value == nil {
		return nil
	}
	array, ok := value.([]any)
	if !ok {
		n.warn(fieldName, fmt.Sprintf("has JSON type %s; expected an array", jsonValueType(value)))
	}
	return array
}

func (n *metricNormalizer) firstStringField(path string, value any, fields ...string) string {
	for _, name := range fields {
		if fieldValue := field(value, name); fieldValue != nil {
			return n.stringField(path+"."+name, fieldValue)
		}
	}
	return ""
}

func numericValueProblem(value any) string {
	switch typed := value.(type) {
	case string:
		return "contains a string that is not a finite numeric value; expected a number, numeric string, or boolean"
	case json.Number:
		return "contains a JSON number that cannot be represented as a finite float"
	case float64:
		return "contains a non-finite JSON number"
	default:
		return fmt.Sprintf("has JSON type %s; expected a number, numeric string, or boolean", jsonValueType(typed))
	}
}

func stringValueProblem(value any) string {
	return fmt.Sprintf("has JSON type %s; expected a string, number, or boolean", jsonValueType(value))
}

func isStringScalar(value any) bool {
	switch value.(type) {
	case string, json.Number, float64, bool:
		return true
	default:
		return false
	}
}

func jsonValueType(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case json.Number, float64:
		return "number"
	case string:
		return "string"
	case bool:
		return "boolean"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	default:
		return fmt.Sprintf("%T", value)
	}
}

func (n *metricNormalizer) add(name string, value float64, labels map[string]string) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		n.warn(name, "non-finite numeric value")
		return
	}
	definition, ok := METRIC_DEFINITION_BY_NAME[name]
	if !ok || definition.Kind != METRIC_GAUGE {
		n.warn(name, "metric is not defined as a gauge")
		return
	}
	if len(definition.Labels) != len(labels) {
		n.warn(name, "unexpected label set")
		return
	}
	orderedLabels := make(map[string]string, len(definition.Labels))
	for _, label := range definition.Labels {
		orderedLabels[label] = labels[label]
	}
	key := sampleKey(name, orderedLabels)
	n.samples[key] = MetricSample{Name: name, Labels: orderedLabels, Value: value}
}

func (n *metricNormalizer) addScalar(name string, value any) {
	n.addNumber(name, value, nil, name)
}

func (n *metricNormalizer) addLabeled(name string, value any, labelNames ...string) {
	labels := make(map[string]string, len(labelNames))
	for _, label := range labelNames {
		labels[label] = ""
	}
	n.addNumber(name, value, labels, name)
}

func (n *metricNormalizer) warn(endpoint, reason string) {
	message := endpoint + ": " + reason
	if len(n.warnings) < 100 {
		n.warnings = append(n.warnings, message)
	}
}

func (n *metricNormalizer) iptv() {
	root := n.value("iptv", "iptv")
	for index, rawChannel := range n.arrayField("iptv.iptv", root) {
		channelPath := fmt.Sprintf("iptv.iptv[%d]", index)
		channel := n.objectField(channelPath, rawChannel)
		label := n.firstStringField(channelPath, channel, "name", "channel", "id")
		if label == "" {
			label = strconv.Itoa(index)
		}
		n.add("bbox_iptv_channel", 1, map[string]string{"channel": label})
	}
	n.addNumber("bbox_iptv_igmp_enable", n.value("iptv_diags", "igmp", "enable"), nil, "iptv_diags.igmp.enable")
	n.addNumber("bbox_iptv_igmp_state", n.value("iptv_diags", "igmp", "state"), nil, "iptv_diags.igmp.state")
	multicast := n.stringField("iptv_diags.iptv.multicast.state", n.value("iptv_diags", "iptv", "multicast", "state"))
	platform := n.stringField("iptv_diags.iptv.platform.state", n.value("iptv_diags", "iptv", "platform", "state"))
	if multicast != "" || platform != "" {
		n.add("bbox_iptv_diagnostics_info", 1, map[string]string{"multicast_state": multicast, "platform_state": platform})
	}
}

func (n *metricNormalizer) wan() {
	n.addNumber("bbox_wan_internet_state", n.value("wan_ip", "wan", "internet", "state"), nil, "wan_ip.wan.internet.state")
	n.addNumber("bbox_wan_interface_state", n.value("wan_ip", "wan", "interface", "state"), nil, "wan_ip.wan.interface.state")
	n.addNumber("bbox_wan_ftth_state", n.value("device", "device", "using", "ftth"), nil, "device.device.using.ftth")

	ftthMode := n.stringField("wan_ftth_stats.wan.ftth.mode", n.value("wan_ftth_stats", "wan", "ftth", "mode"))
	ftthState := n.stringField("wan_ftth_stats.wan.ftth.state", n.value("wan_ftth_stats", "wan", "ftth", "state"))
	if ftthMode != "" || ftthState != "" {
		n.add("bbox_wan_ftth_info", 1, map[string]string{"mode": ftthMode, "state": ftthState})
	}

	for _, direction := range []struct {
		key      string
		transmit string
		receive  string
	}{
		{key: "tx", transmit: "transmitted", receive: "transmitted"},
		{key: "rx", transmit: "received", receive: "received"},
	} {
		prefix := "bbox_wan_" + direction.transmit + "_"
		n.addNumber(prefix+"bytes", n.value("wan_ip_stats", "wan", "ip", "stats", direction.key, "bytes"), nil, "wan_ip_stats."+direction.key+".bytes")
		n.addNumber(prefix+"packets", n.value("wan_ip_stats", "wan", "ip", "stats", direction.key, "packets"), nil, "wan_ip_stats."+direction.key+".packets")
		n.addNumber(prefix+"packets_errors", n.value("wan_ip_stats", "wan", "ip", "stats", direction.key, "packetserrors"), nil, "wan_ip_stats."+direction.key+".packetserrors")
		n.addNumber(prefix+"packets_discards", n.value("wan_ip_stats", "wan", "ip", "stats", direction.key, "packetsdiscards"), nil, "wan_ip_stats."+direction.key+".packetsdiscards")
		n.addNumber(prefix+"line_occupation", n.value("wan_ip_stats", "wan", "ip", "stats", direction.key, "occupation"), nil, "wan_ip_stats."+direction.key+".occupation")
		n.addNumber(prefix+"bandwidth_bits_per_second", scaled(n.value("wan_ip_stats", "wan", "ip", "stats", direction.key, "bandwidth"), 1000), nil, "wan_ip_stats."+direction.key+".bandwidth")
		n.addNumber(prefix+"bandwidth_max_bits_per_second", scaled(n.value("wan_ip_stats", "wan", "ip", "stats", direction.key, "maxBandwidth"), 1000), nil, "wan_ip_stats."+direction.key+".maxBandwidth")
	}

	diagnostics := n.objectField("wan_diags.diags", n.value("wan_diags", "diags"))
	for _, kind := range sortedKeys(diagnostics) {
		for index, rawItem := range n.arrayField("wan_diags.diags."+kind, diagnostics[kind]) {
			item := n.objectField(fmt.Sprintf("wan_diags.diags.%s[%d]", kind, index), rawItem)
			labels := map[string]string{
				"type":     kind,
				"protocol": n.stringField(fmt.Sprintf("wan_diags.diags.%s[%d].protocol", kind, index), field(item, "protocol")),
				"index":    strconv.Itoa(index),
			}
			for _, metric := range []struct {
				name  string
				field string
			}{
				{"bbox_wan_diagnostics_min", "min"},
				{"bbox_wan_diagnostics_max", "max"},
				{"bbox_wan_diagnostics_avg", "average"},
				{"bbox_wan_diagnostics_success", "success"},
				{"bbox_wan_diagnostics_error", "error"},
				{"bbox_wan_diagnostics_tries", "tries"},
			} {
				n.addNumber(metric.name, field(item, metric.field), labels, "wan_diags."+kind+"."+metric.field)
			}
		}
	}
}

func (n *metricNormalizer) lan() {
	stats := []struct {
		field string
		name  string
	}{
		{"tx.bytes", "bbox_lan_transmitted_bytes"},
		{"tx.packets", "bbox_lan_transmitted_packets"},
		{"tx.packetserrors", "bbox_lan_transmitted_packets_errors"},
		{"tx.packetsdiscards", "bbox_lan_transmitted_packets_discards"},
		{"rx.bytes", "bbox_lan_received_bytes"},
		{"rx.packets", "bbox_lan_received_packets"},
		{"rx.packetserrors", "bbox_lan_received_packets_errors"},
		{"rx.packetsdiscards", "bbox_lan_received_packets_discards"},
	}
	for _, item := range stats {
		path := strings.Split(item.field, ".")
		n.addNumber(item.name, n.value("lan_stats", append([]string{"lan", "stats"}, path...)...), nil, "lan_stats."+item.field)
	}

	portStats := n.arrayField("lan_stats.lan.stats.port", n.value("lan_stats", "lan", "stats", "port"))
	for index, rawPort := range portStats {
		portPath := fmt.Sprintf("lan.stats.port[%d]", index)
		port := n.objectField(portPath, rawPort)
		portLabel := n.stringField(portPath+".index", field(port, "index"))
		for _, item := range []struct {
			direction string
			field     string
			name      string
			scale     float64
		}{
			{"tx", "bytes", "bbox_lan_port_transmitted_bytes", 1},
			{"tx", "packets", "bbox_lan_port_transmitted_packets", 1},
			{"tx", "bandwidth", "bbox_lan_port_transmitted_bandwidth_bits_per_second", 1000},
			{"rx", "bytes", "bbox_lan_port_received_bytes", 1},
			{"rx", "packets", "bbox_lan_port_received_packets", 1},
			{"rx", "bandwidth", "bbox_lan_port_received_bandwidth_bits_per_second", 1000},
		} {
			value := field(field(port, item.direction), item.field)
			n.addNumber(item.name, scaled(value, item.scale), map[string]string{"port": portLabel}, "lan_stats.port."+item.direction+"."+item.field)
		}
	}
}

func (n *metricNormalizer) hosts() {
	rawHosts := n.value("hosts", "hosts", "list")
	_, n.hostsListAvailable = rawHosts.([]any)
	hosts := n.arrayField("hosts.hosts.list", rawHosts)
	activeHosts := lo.Filter(hosts, func(host any, _ int) bool {
		number, ok := numericValue(field(host, "active"))
		return ok && number == 1
	})
	n.add("bbox_lan_connected_devices", float64(len(activeHosts)), nil)
	for index, rawHost := range hosts {
		hostPath := fmt.Sprintf("hosts.list[%d]", index)
		host := n.objectField(hostPath, rawHost)
		labels := map[string]string{
			"id":         n.stringField(hostPath+".id", field(host, "id")),
			"hostname":   n.stringField(hostPath+".hostname", field(host, "hostname")),
			"macaddress": n.stringField(hostPath+".macaddress", field(host, "macaddress")),
			"ipaddress":  n.stringField(hostPath+".ipaddress", field(host, "ipaddress")),
			"link":       n.stringField(hostPath+".link", field(host, "link")),
			"devicetype": n.stringField(hostPath+".devicetype", field(host, "devicetype")),
		}
		n.add("bbox_host_info", 1, labels)
		n.addNumber("bbox_host_active", field(host, "active"), labels, "hosts.active")
		wireless := n.objectField(hostPath+".wireless", field(host, "wireless"))
		n.hostWireless(labels, wireless, hostPath+".wireless")
		for bandIndex, wirelessBand := range n.arrayField(hostPath+".wirelessByBand", field(host, "wirelessByBand")) {
			bandPath := fmt.Sprintf("%s.wirelessByBand[%d]", hostPath, bandIndex)
			n.hostWireless(labels, n.objectField(bandPath, wirelessBand), bandPath)
		}
	}
}

func (n *metricNormalizer) hostWireless(hostLabels map[string]string, wireless map[string]any, fieldPath string) {
	labels := map[string]string{
		"id":         hostLabels["id"],
		"hostname":   hostLabels["hostname"],
		"macaddress": hostLabels["macaddress"],
		"band":       n.stringField(fieldPath+".band", field(wireless, "band")),
	}
	for _, item := range []struct {
		field string
		name  string
	}{
		{"txUsage", "bbox_host_wireless_transmitted_usage"},
		{"rxUsage", "bbox_host_wireless_received_usage"},
		{"estimatedRate", "bbox_host_wireless_estimated_rate"},
		{"rssi0", "bbox_host_wireless_rssi"},
		{"mcs", "bbox_host_wireless_mcs"},
		{"rate", "bbox_host_wireless_rate"},
	} {
		n.addNumber(item.name, field(wireless, item.field), labels, "hosts.wireless."+item.field)
	}
}

func (n *metricNormalizer) device() {
	device := n.objectField("device.device", n.value("device", "device"))
	model := n.stringField("device.device.model", n.value("device", "device", "model"))
	modelClass := n.stringField("device.device.class", n.value("device", "device", "class"))
	if model != "" || modelClass != "" {
		n.add("bbox_device_model_name", 1, map[string]string{"model_name": model, "model_class": modelClass})
	}
	using := n.objectField("device.device.using", field(device, "using"))
	for _, technology := range sortedKeys(using) {
		n.addNumber("bbox_device_fai_usage", using[technology], map[string]string{"technology": technology}, "device.using."+technology)
	}
	n.addNumber("bbox_wan_ftth_state", using["ftth"], nil, "device.using.ftth")
	n.addNumber("bbox_device_status", field(device, "status"), nil, "device.status")
	n.addNumber("bbox_device_number_of_boots", firstField(device, "numberofboots", "number_of_boots"), nil, "device.numberofboots")
	n.addNumber("bbox_device_uptime_seconds", field(device, "uptime"), nil, "device.uptime")

	cpu := n.objectField("device_cpu.device.cpu", n.value("device_cpu", "device", "cpu"))
	for mode, value := range n.objectField("device_cpu.device.cpu.time", field(cpu, "time")) {
		n.addNumber("bbox_device_cpu", value, map[string]string{"mode": mode}, "device_cpu.cpu.time."+mode)
	}
	for state, value := range n.objectField("device_cpu.device.cpu.process", field(cpu, "process")) {
		n.addNumber("bbox_device_process", value, map[string]string{"state": state}, "device_cpu.cpu.process."+state)
	}
	for sensor, value := range n.objectField("device_cpu.device.cpu.temperature", field(cpu, "temperature")) {
		n.addNumber("bbox_device_temperature", value, map[string]string{"sensor": sensor}, "device_cpu.cpu.temperature."+sensor)
	}
	for kind, value := range n.objectField("device_memory.device.mem", n.value("device_memory", "device", "mem")) {
		n.addNumber("bbox_device_memory", value, map[string]string{"kind": kind}, "device_memory.mem."+kind)
	}
}

func (n *metricNormalizer) wireless() {
	for _, source := range []struct {
		endpoint string
		band     string
	}{
		{"wireless", "main"},
		{"wireless_24", "24"},
		{"wireless_5", "5"},
		{"wireless_6", "6"},
	} {
		wireless := n.objectField(source.endpoint+".wireless", n.value(source.endpoint, "wireless"))
		n.walkRadio(n.objectField(source.endpoint+".wireless.radio", field(wireless, "radio")), source.band)
		n.walkSSID(n.objectField(source.endpoint+".wireless.ssid", field(wireless, "ssid")), "")
		n.walkScheduler(n.objectField(source.endpoint+".wireless.scheduler", field(wireless, "scheduler")), source.band)
	}
	for _, source := range []struct {
		endpoint string
		band     string
	}{
		{"wireless_24_stats", "24"},
		{"wireless_5_stats", "5"},
		{"wireless_6_stats", "6"},
	} {
		ssid := n.objectField(source.endpoint+".wireless.ssid", n.value(source.endpoint, "wireless", "ssid"))
		labels := map[string]string{
			"band": source.band,
			"ssid": n.stringField(source.endpoint+".wireless.ssid.id", field(ssid, "id")),
		}
		stats := n.objectField(source.endpoint+".wireless.ssid.stats", field(ssid, "stats"))
		for _, item := range []struct {
			direction string
			field     string
			name      string
		}{
			{"tx", "bytes", "bbox_wireless_transmitted_bytes"},
			{"tx", "packets", "bbox_wireless_transmitted_packets"},
			{"tx", "packetserrors", "bbox_wireless_transmitted_packets_errors"},
			{"tx", "packetsdiscards", "bbox_wireless_transmitted_packets_discards"},
			{"rx", "bytes", "bbox_wireless_received_bytes"},
			{"rx", "packets", "bbox_wireless_received_packets"},
			{"rx", "packetserrors", "bbox_wireless_received_packets_errors"},
			{"rx", "packetsdiscards", "bbox_wireless_received_packets_discards"},
		} {
			n.addNumber(item.name, field(field(stats, item.direction), item.field), labels, source.endpoint+"."+item.direction+"."+item.field)
		}
	}
}

func (n *metricNormalizer) walkRadio(radio map[string]any, band string) {
	if len(radio) == 0 {
		return
	}
	if hasAny(radio, "enable", "state", "channel", "current_channel", "current_bandwidth") {
		for _, item := range []struct {
			field string
			name  string
		}{
			{"enable", "bbox_wireless_radio_enable"},
			{"state", "bbox_wireless_radio_state"},
			{"channel", "bbox_wireless_radio_channel"},
			{"current_channel", "bbox_wireless_radio_current_channel"},
			{"current_bandwidth", "bbox_wireless_radio_current_bandwidth"},
		} {
			n.addNumber(item.name, field(radio, item.field), map[string]string{"band": band}, "wireless.radio."+item.field)
		}
	}
	for _, key := range sortedKeys(radio) {
		// ecoMode is a power-saving setting of a radio, not another band.
		if child, ok := radio[key].(map[string]any); ok && key != "ecoMode" {
			n.walkRadio(child, wirelessBandName(band, key))
		}
	}
}

func (n *metricNormalizer) walkSSID(ssid map[string]any, prefix string) {
	for _, key := range sortedKeys(ssid) {
		value, ok := ssid[key].(map[string]any)
		if !ok {
			continue
		}
		band := wirelessBandName(prefix, key)
		if hasAny(value, "enable", "hidden", "wps") {
			labels := map[string]string{"band": band}
			n.addNumber("bbox_wireless_ssid_enable", field(value, "enable"), labels, "wireless.ssid.enable")
			n.addNumber("bbox_wireless_ssid_hidden", field(value, "hidden"), labels, "wireless.ssid.hidden")
			wps := n.objectField("wireless.ssid.wps", field(value, "wps"))
			n.addNumber("bbox_wireless_wps_enable", field(wps, "enable"), labels, "wireless.ssid.wps.enable")
			n.addNumber("bbox_wireless_wps_available", field(wps, "available"), labels, "wireless.ssid.wps.available")
			continue
		}
		n.walkSSID(value, band)
	}
}

func (n *metricNormalizer) walkScheduler(scheduler map[string]any, band string) {
	if value := field(scheduler, "enable"); value != nil {
		n.addNumber("bbox_wireless_scheduler_enable", value, map[string]string{"band": band}, "wireless.scheduler.enable")
	}
}

func (n *metricNormalizer) dns() {
	for _, item := range []struct {
		field string
		name  string
	}{
		{"nbqueries", "bbox_dns_number_of_queries"},
		{"min", "bbox_dns_min"},
		{"max", "bbox_dns_max"},
		{"avg", "bbox_dns_average"},
	} {
		n.addNumber(item.name, n.value("dns_stats", "dns", item.field), nil, "dns."+item.field)
	}
}

func (n *metricNormalizer) services() {
	var walk func(map[string]any, string)
	walk = func(value map[string]any, prefix string) {
		for _, key := range sortedKeys(value) {
			child, ok := value[key].(map[string]any)
			if !ok {
				continue
			}
			name := key
			if prefix != "" {
				name = prefix + "_" + key
			}
			status := field(child, "status")
			if status == nil {
				status = field(child, "enable")
			}
			n.addNumber("bbox_service_status", status, map[string]string{"service": name}, "services."+name)
			walk(child, name)
		}
	}
	walk(n.objectField("services.services", n.value("services", "services")), "")
}

func decodeValue(raw json.RawMessage) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if decoder.More() {
		return nil, errors.New("multiple JSON values")
	}
	return value, nil
}

func firstRecord(value any) any {
	array := arrayValue(value)
	if len(array) == 0 {
		return value
	}
	return array[0]
}

func field(value any, key string) any {
	if object, ok := value.(map[string]any); ok {
		return object[key]
	}
	return nil
}

func firstField(value any, keys ...string) any {
	for _, key := range keys {
		if result := field(value, key); result != nil {
			return result
		}
	}
	return nil
}

func objectValue(value any) map[string]any {
	object, _ := value.(map[string]any)
	return object
}

func arrayValue(value any) []any {
	array, _ := value.([]any)
	return array
}

func lookupDotted(value any, path []string) any {
	for _, key := range path {
		value = field(value, key)
		if value == nil {
			return nil
		}
	}
	return value
}

func stringValue(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	default:
		return ""
	}
}

func numericValue(value any) (float64, bool) {
	switch typed := value.(type) {
	case json.Number:
		number, err := typed.Float64()
		return number, err == nil && !math.IsNaN(number) && !math.IsInf(number, 0)
	case float64:
		return typed, !math.IsNaN(typed) && !math.IsInf(typed, 0)
	case string:
		number, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return number, err == nil && !math.IsNaN(number) && !math.IsInf(number, 0)
	case bool:
		if typed {
			return 1, true
		}
		return 0, true
	default:
		return 0, false
	}
}

func scaled(value any, multiplier float64) any {
	number, ok := numericValue(value)
	if !ok {
		return value
	}
	return number * multiplier
}

func hasAny(value map[string]any, keys ...string) bool {
	for _, key := range keys {
		if _, ok := value[key]; ok {
			return true
		}
	}
	return false
}

func wirelessBandName(prefix, band string) string {
	if prefix == "" || prefix == "main" {
		return band
	}
	return prefix + "_" + band
}

func sortedKeys(value map[string]any) []string {
	keys := make([]string, 0, len(value))
	for key := range value {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sampleKey(name string, labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var builder strings.Builder
	builder.WriteString(name)
	for _, key := range keys {
		builder.WriteByte(0)
		builder.WriteString(key)
		builder.WriteByte('=')
		builder.WriteString(labels[key])
	}
	return builder.String()
}

func ValidateMetricSamples(samples []MetricSample) error {
	for _, sample := range samples {
		definition, ok := METRIC_DEFINITION_BY_NAME[sample.Name]
		if !ok {
			return fmt.Errorf("unknown metric %q", sample.Name)
		}
		if definition.Kind != METRIC_GAUGE {
			return fmt.Errorf("metric %q does not accept a captured gauge sample", sample.Name)
		}
		if len(sample.Labels) != len(definition.Labels) {
			return fmt.Errorf("metric %q has an invalid number of labels", sample.Name)
		}
		for _, label := range definition.Labels {
			if _, ok := sample.Labels[label]; !ok {
				return fmt.Errorf("metric %q is missing label %q", sample.Name, label)
			}
		}
	}
	return nil
}

func NewJSONDecoder(raw []byte) *json.Decoder {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	return decoder
}

package bbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const MAX_SAMPLE_DIRECTORY_DEPTH = 3

type SampleSet struct {
	Directory        string
	Capture          Capture
	Identity         DeviceIdentity
	PresentEndpoints map[string]bool
	Issues           []string
}

type ProfileCompatibility struct {
	ProfileID  string
	Compatible bool
	Issues     []string
	Warnings   []string
}

func WriteSampleCapture(root string, capture Capture) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("sample root directory must not be empty")
	}
	if len(capture.Responses) == 0 {
		return "", fmt.Errorf("capture contains no raw responses")
	}

	endpointsByName := make(map[string]Endpoint, len(SAMPLE_ENDPOINTS))
	for _, endpoint := range SAMPLE_ENDPOINTS {
		endpointsByName[endpoint.Name] = endpoint
	}
	for name := range capture.Responses {
		if _, ok := endpointsByName[name]; !ok {
			return "", fmt.Errorf("capture contains unknown endpoint %q", name)
		}
	}
	formattedResponses := make(map[string][]byte, len(capture.Responses))
	for _, endpoint := range SAMPLE_ENDPOINTS {
		raw, ok := capture.Responses[endpoint.Name]
		if !ok {
			continue
		}
		if !json.Valid(raw) {
			return "", fmt.Errorf("response for endpoint %q is not valid JSON", endpoint.Path)
		}
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, raw, "", "  "); err != nil {
			return "", fmt.Errorf("format response for endpoint %q: %w", endpoint.Path, err)
		}
		pretty.WriteByte('\n')
		formattedResponses[endpoint.Name] = pretty.Bytes()
	}

	identity, _ := IdentifyDeviceWithWarnings(capture.Responses["device"])
	if identity.Manufacturer == "" {
		if selection, err := SelectProfile(identity, ""); err == nil {
			identity.Manufacturer = selection.Profile.Manufacturer
		}
	}
	directory := filepath.Join(
		root,
		samplePathComponent(identity.Manufacturer),
		samplePathComponent(identity.Model),
		samplePathComponent(identity.Firmware),
	)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", fmt.Errorf("create sample directory %q: %w", directory, err)
	}

	for _, endpoint := range SAMPLE_ENDPOINTS {
		filename := strings.ReplaceAll(strings.TrimPrefix(endpoint.Path, "/"), "/", "-") + ".json"
		path := filepath.Join(directory, filename)
		_, ok := capture.Responses[endpoint.Name]
		if !ok {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return "", fmt.Errorf("remove stale sample %q: %w", path, err)
			}
			continue
		}
		if err := os.WriteFile(path, formattedResponses[endpoint.Name], 0o600); err != nil {
			return "", fmt.Errorf("write sample %q: %w", path, err)
		}
	}
	return directory, nil
}

func LoadSampleSets(root string) ([]SampleSet, error) {
	var directories []string
	if err := findSampleDirectories(root, MAX_SAMPLE_DIRECTORY_DEPTH, &directories); err != nil {
		return nil, fmt.Errorf("find router samples under %q: %w", root, err)
	}
	if len(directories) == 0 {
		return nil, fmt.Errorf("no sample directories containing device.json found under %q", root)
	}

	sets := make([]SampleSet, 0, len(directories))
	for _, directory := range directories {
		set, err := loadSampleSet(directory)
		if err != nil {
			return nil, err
		}
		sets = append(sets, set)
	}
	return sets, nil
}

func CompareSampleSet(set SampleSet) []ProfileCompatibility {
	results := make([]ProfileCompatibility, 0, len(PROFILE_REGISTRY))
	for _, profile := range PROFILE_REGISTRY {
		result := ProfileCompatibility{ProfileID: profile.ID}
		result.Issues = append(result.Issues, set.Issues...)
		for _, endpoint := range METRIC_ENDPOINTS {
			if !set.PresentEndpoints[endpoint.Name] {
				result.Issues = append(result.Issues, fmt.Sprintf("missing sample for endpoint %s", endpoint.Path))
			}
		}
		if !profile.matchesModel(set.Identity) {
			result.Issues = append(result.Issues, fmt.Sprintf(
				"profile model does not match detected manufacturer %q, model %q, class %q",
				set.Identity.Manufacturer, set.Identity.Model, set.Identity.ModelClass,
			))
		} else if strings.TrimSpace(set.Identity.Firmware) == "" ||
			!containsFold(profile.FirmwareVersions, set.Identity.Firmware) {
			result.Warnings = append(result.Warnings, fmt.Sprintf(
				"firmware %q is not listed as validated by profile %q",
				set.Identity.Firmware, profile.ID,
			))
		}

		normalized := Normalize(set.Capture, profile)
		for _, warning := range normalized.Warnings {
			result.Issues = append(result.Issues, "normalization: "+warning)
		}
		if err := ValidateMetricSamples(normalized.Metrics); err != nil {
			result.Issues = append(result.Issues, "metric validation: "+err.Error())
		}
		sort.Strings(result.Issues)
		sort.Strings(result.Warnings)
		result.Compatible = len(result.Issues) == 0
		results = append(results, result)
	}
	return results
}

func findSampleDirectories(root string, depth int, directories *[]string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".json" {
			*directories = append(*directories, root)
			return nil
		}
	}
	if depth == 0 {
		return nil
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if err := findSampleDirectories(filepath.Join(root, entry.Name()), depth-1, directories); err != nil {
			return err
		}
	}
	return nil
}

func loadSampleSet(directory string) (SampleSet, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return SampleSet{}, fmt.Errorf("read sample directory %q: %w", directory, err)
	}
	endpointByFilename := make(map[string]string, len(SAMPLE_ENDPOINTS))
	metricEndpoints := make(map[string]bool, len(METRIC_ENDPOINTS))
	for _, endpoint := range METRIC_ENDPOINTS {
		metricEndpoints[endpoint.Name] = true
	}
	for _, endpoint := range SAMPLE_ENDPOINTS {
		filename := strings.ReplaceAll(strings.TrimPrefix(endpoint.Path, "/"), "/", "-") + ".json"
		endpointByFilename[filename] = endpoint.Name
	}
	set := SampleSet{
		Directory:        directory,
		Capture:          Capture{Responses: make(map[string]json.RawMessage, len(SAMPLE_ENDPOINTS))},
		PresentEndpoints: make(map[string]bool, len(METRIC_ENDPOINTS)),
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		endpointName, ok := endpointByFilename[entry.Name()]
		if !ok {
			set.Issues = append(set.Issues, fmt.Sprintf("unrecognized sample file %q", entry.Name()))
			continue
		}
		if metricEndpoints[endpointName] {
			set.PresentEndpoints[endpointName] = true
		}
		path := filepath.Join(directory, entry.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			set.Issues = append(set.Issues, fmt.Sprintf("read sample %q: %v", entry.Name(), err))
			continue
		}
		if !json.Valid(raw) {
			set.Issues = append(set.Issues, fmt.Sprintf("sample %q is not valid JSON", entry.Name()))
			continue
		}
		set.Capture.Responses[endpointName] = raw
	}
	var identityWarnings []string
	set.Identity, identityWarnings = IdentifyDeviceWithWarnings(set.Capture.Responses["device"])
	if set.Identity.Manufacturer == "" {
		if selection, err := SelectProfile(set.Identity, ""); err == nil {
			set.Identity.Manufacturer = selection.Profile.Manufacturer
		}
	}
	set.Issues = append(set.Issues, identityWarnings...)
	sort.Strings(set.Issues)
	return set, nil
}

func samplePathComponent(value string) string {
	var builder strings.Builder
	for _, character := range strings.TrimSpace(value) {
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' || character == '-' || character == '_' || character == '.' {
			builder.WriteRune(character)
		} else {
			builder.WriteByte('_')
		}
	}
	component := strings.Trim(builder.String(), "._")
	if component == "" {
		return "unknown"
	}
	return component
}

package bbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteAndCompareSampleCapture(t *testing.T) {
	root := t.TempDir()
	capture := completeSampleCapture()

	directory, err := WriteSampleCapture(root, capture)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(directory, root+string(filepath.Separator)) {
		t.Fatalf("sample directory %q is outside root %q", directory, root)
	}

	sets, err := LoadSampleSets(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(sets) != 1 {
		t.Fatalf("loaded %d sample sets, want 1", len(sets))
	}
	if sets[0].Identity.Manufacturer != "Sagemcom" ||
		sets[0].Identity.Model != "F@st5688b" || sets[0].Identity.Firmware != "25.1.22" {
		t.Fatalf("detected identity = %+v", sets[0].Identity)
	}
	if _, ok := sets[0].Capture.Responses["wireless_7"]; !ok {
		t.Fatal("sample-only wireless/7 response was not loaded")
	}
	results := CompareSampleSet(sets[0])
	if len(results) != len(PROFILE_REGISTRY) {
		t.Fatalf("got %d profile results, want %d", len(results), len(PROFILE_REGISTRY))
	}
	compatibleProfileFound := false
	for _, result := range results {
		if result.ProfileID == SAGEMCOM_FAST5688B_25_1_22.ID {
			compatibleProfileFound = result.Compatible && len(result.Issues) == 0
		}
	}
	if !compatibleProfileFound {
		t.Fatalf("matching profile was not compatible: %+v", results)
	}

	previousSample, err := os.ReadFile(filepath.Join(directory, "wireless-6.json"))
	if err != nil {
		t.Fatal(err)
	}
	invalidCapture := completeSampleCapture()
	invalidCapture.Responses["wireless_6"] = json.RawMessage(`not-json`)
	if _, err := WriteSampleCapture(root, invalidCapture); err == nil {
		t.Fatal("invalid raw JSON response was accepted")
	}
	currentSample, err := os.ReadFile(filepath.Join(directory, "wireless-6.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(currentSample) != string(previousSample) {
		t.Fatal("invalid capture changed an existing sample")
	}

	partialCapture := completeSampleCapture()
	delete(partialCapture.Responses, "wireless_6")
	delete(partialCapture.Responses, "wireless_7")
	if _, err := WriteSampleCapture(root, partialCapture); err != nil {
		t.Fatal(err)
	}
	sets, err = LoadSampleSets(root)
	if err != nil {
		t.Fatal(err)
	}
	results = CompareSampleSet(sets[0])
	missingEndpointFound := false
	for _, result := range results {
		if result.ProfileID == SAGEMCOM_FAST5688B_25_1_22.ID {
			missingEndpointFound = !result.Compatible &&
				containsIssue(result.Issues, "missing sample for endpoint /wireless/6")
		}
	}
	if !missingEndpointFound {
		t.Fatalf("missing endpoint was not reported: %+v", results)
	}
}

func TestLoadSampleSetReportsInvalidAndUnrecognizedFiles(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "device.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "unexpected-endpoint.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	sets, err := LoadSampleSets(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(sets) != 1 {
		t.Fatalf("loaded %d sample sets, want 1", len(sets))
	}
	invalidJSONFound := false
	for _, issue := range sets[0].Issues {
		invalidJSONFound = invalidJSONFound ||
			strings.Contains(issue, "device.json") && strings.Contains(issue, "valid JSON")
	}
	if !invalidJSONFound {
		t.Fatal("invalid JSON was not reported")
	}
	results := CompareSampleSet(sets[0])
	if len(results) != len(PROFILE_REGISTRY) {
		t.Fatalf("got %d profile results, want %d", len(results), len(PROFILE_REGISTRY))
	}
	for _, result := range results {
		if !containsIssue(result.Issues, `unrecognized sample file "unexpected-endpoint.json"`) {
			t.Errorf("unrecognized sample file was not reported for profile %q: %v", result.ProfileID, result.Issues)
		}
	}
}

func completeSampleCapture() Capture {
	responses := make(map[string]json.RawMessage, len(SAMPLE_ENDPOINTS))
	for _, endpoint := range SAMPLE_ENDPOINTS {
		responses[endpoint.Name] = json.RawMessage(`[]`)
	}
	responses["device"] = json.RawMessage(
		`[{"device":{"manufacturer":"Sagemcom","modelname":"F@st5688b","main":{"version":"25.1.22"}}}]`,
	)
	return Capture{Responses: responses}
}

func containsIssue(issues []string, wanted string) bool {
	for _, issue := range issues {
		if issue == wanted {
			return true
		}
	}
	return false
}

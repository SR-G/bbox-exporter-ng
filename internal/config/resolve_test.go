package config

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SR-G/argweave"
)

func TestSelectDialIP(t *testing.T) {
	tests := []struct {
		name            string
		boxURL          string
		explicitAddress string
		fallbackAddress string
		lookupAddresses []string
		lookupError     error
		wantAddress     string
		wantFallback    bool
		wantLookup      bool
		wantError       bool
	}{
		{
			name:            "uses fallback when hostname lookup fails",
			boxURL:          "https://mabbox.bytel.fr",
			fallbackAddress: "192.168.1.254",
			lookupError:     errors.New("no such host"),
			wantAddress:     "192.168.1.254",
			wantFallback:    true,
			wantLookup:      true,
		},
		{
			name:            "keeps hostname when lookup succeeds",
			boxURL:          "https://mabbox.bytel.fr",
			fallbackAddress: "192.168.1.254",
			lookupAddresses: []string{"192.168.1.254"},
			wantLookup:      true,
		},
		{
			name:            "explicit override skips lookup",
			boxURL:          "https://mabbox.bytel.fr",
			explicitAddress: "192.168.1.10",
			fallbackAddress: "192.168.1.254",
			wantAddress:     "192.168.1.10",
		},
		{
			name:            "IP URL skips lookup",
			boxURL:          "https://192.168.1.254",
			fallbackAddress: "192.168.1.254",
		},
		{
			name:        "disabled fallback reports resolution error",
			boxURL:      "https://mabbox.bytel.fr",
			lookupError: errors.New("no such host"),
			wantLookup:  true,
			wantError:   true,
		},
		{
			name:            "empty lookup result uses fallback",
			boxURL:          "https://mabbox.bytel.fr",
			fallbackAddress: "192.168.1.254",
			wantLookup:      true,
			wantAddress:     "192.168.1.254",
			wantFallback:    true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lookupCalled := false
			lookup := func(_ context.Context, host string) ([]string, error) {
				lookupCalled = true
				if host != "mabbox.bytel.fr" {
					t.Fatalf("lookup host = %q, want mabbox.bytel.fr", host)
				}
				return test.lookupAddresses, test.lookupError
			}

			address, usedFallback, err := SelectDialIP(
				context.Background(), test.boxURL, test.explicitAddress, test.fallbackAddress, lookup,
			)
			if (err != nil) != test.wantError {
				t.Fatalf("error = %v, wantError %t", err, test.wantError)
			}
			if address != test.wantAddress || usedFallback != test.wantFallback {
				t.Fatalf("got address %q, fallback %t; want %q, %t", address, usedFallback, test.wantAddress, test.wantFallback)
			}
			if lookupCalled != test.wantLookup {
				t.Fatalf("lookup called = %t, want %t", lookupCalled, test.wantLookup)
			}
		})
	}
}

func TestValidateFallbackAddressMustBeIP(t *testing.T) {
	config := Config{
		BoxURL:              "https://mabbox.bytel.fr",
		FallbackAddress:     "not-an-ip",
		MetricsAddress:      "127.0.0.1:9100",
		MetricsPath:         "/metrics",
		JSONPath:            "/json",
		ScrapeTimeout:       "60s",
		PollInterval:        "30s",
		IdleTimeout:         "5m",
		DemandDriven:        true,
		EndpointConcurrency: 2,
	}

	for _, err := range config.Validate() {
		if err.Error() == "BBOX_EXPORTER_FALLBACK_ADDRESS must be an IP address" {
			return
		}
	}
	t.Fatal("expected invalid fallback address to be rejected")
}

func TestHTTPConfiguration(t *testing.T) {
	cfg := Config{}
	parser, err := argweave.New(&cfg, argweave.AppConfig{Name: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := parser.Parse([]string{"--box-password", "test-password", "--auth-token", "test-token"}); err != nil {
		t.Fatal(err)
	}
	output, err := parser.ConfigJSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(output), "test-token") {
		t.Fatalf("configuration output leaked token: %s", output)
	}

	for _, field := range []string{"metrics", "json"} {
		t.Run(field+" path is reserved", func(t *testing.T) {
			changed := cfg
			if field == "metrics" {
				changed.MetricsPath = "/readyz"
			} else {
				changed.JSONPath = "/readyz"
			}
			if len(changed.Validate()) == 0 {
				t.Fatal("expected reserved path to be rejected")
			}
		})
	}
	for _, token := range []string{"invalid token", "invalid\x00token", "é"} {
		cfg.AuthToken = token
		if len(cfg.Validate()) == 0 {
			t.Fatalf("expected token %q to be rejected", token)
		}
	}
}

func TestCompareSamplesDoesNotRequireRouterPassword(t *testing.T) {
	cfg := Config{}
	parser, err := argweave.New(&cfg, argweave.AppConfig{Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.Parse([]string{"--compare-samples", "--samples-dir", "reference/samples"}); err != nil {
		t.Fatalf("offline sample comparison should not require a router password: %v", err)
	}
	if cfg.SamplesDir != "reference/samples" || !cfg.CompareSamples || cfg.RetrieveSamples {
		t.Fatalf("sample configuration = %+v", cfg)
	}
}

func TestDefaultPollInterval(t *testing.T) {
	t.Setenv("BBOX_EXPORTER_POLL_INTERVAL", "")
	cfg := Config{}
	parser, err := argweave.New(&cfg, argweave.AppConfig{Name: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := parser.Parse([]string{"--box-password", "test-password"}); err != nil {
		t.Fatal(err)
	}
	if cfg.PollIntervalDuration() != time.Minute {
		t.Fatalf("default poll interval = %s, want 60s", cfg.PollInterval)
	}
}

func TestMQTTConfiguration(t *testing.T) {
	cfg := Config{}
	parser, err := argweave.New(&cfg, argweave.AppConfig{Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.Parse([]string{
		"--box-password", "test-password", "--mqtt-enabled", "--mqtt-broker", "tcp://127.0.0.1:1883",
		"--mqtt-password", "test-mqtt-password", "--idle-timeout", "0s",
	}); err != nil {
		t.Fatal(err)
	}
	if errs := cfg.Validate(); len(errs) != 0 {
		t.Fatalf("idle timeout should not apply when MQTT is enabled: %v", errs)
	}
	output, err := parser.ConfigJSON()
	if err != nil || strings.Contains(string(output), "test-mqtt-password") {
		t.Fatalf("MQTT password was not redacted: %s (%v)", output, err)
	}
	for _, mutate := range []func(*Config){
		func(c *Config) { c.MQTTBroker = "tcp://user:password@localhost:1883" },
		func(c *Config) { c.MQTTBroker = "tcp://localhost:0" },
		func(c *Config) { c.MQTTDeviceID = "bbox/other" },
		func(c *Config) { c.MQTTDiscoveryPrefix = "homeassistant/+" },
	} {
		invalid := cfg
		mutate(&invalid)
		if len(invalid.Validate()) == 0 {
			t.Fatal("invalid MQTT configuration was accepted")
		}
	}
}

package config

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

//go:generate go run github.com/SR-G/argweave/cmd/weavedoc --type=Config --file=config.go --fields=long,env,default,behavior,description --edit=../../README.md --title="Configuration Reference"
//go:generate go run github.com/SR-G/argweave/cmd/weavehelp --type=Config --file=config.go --name=bbox-exporter-ng --app-version=dev --edit=../../README.md
type Config struct {
	BoxURL              string `arg:"long,env=BBOX_EXPORTER_BOX_URL,default=https://mabbox.bytel.fr,group=Router,help=Base URL of the Bbox API."`
	BoxPassword         string `arg:"long,env=BBOX_EXPORTER_BOX_PASSWORD,secret,group=Router,help=Administrator password for the Bbox."`
	AddressOverride     string `arg:"long,env=BBOX_EXPORTER_ADDRESS_OVERRIDE,group=Router,help=Force connections to the Bbox hostname to use this IP address without DNS lookup. Overrides fallback address."`
	FallbackAddress     string `arg:"long,env=BBOX_EXPORTER_FALLBACK_ADDRESS,default=192.168.1.254,group=Router,help=Use this IP only when the Bbox hostname cannot be resolved at startup. Empty disables fallback."`
	TLSInsecure         bool   `arg:"long,env=BBOX_EXPORTER_TLS_INSECURE,default=false,group=Router,help=Skip certificate verification for the outbound Bbox connection."`
	Profile             string `arg:"long,env=BBOX_EXPORTER_PROFILE,group=Router,help=Optional explicit Bbox model profile ID."`
	SamplesDir          string `arg:"long,env=BBOX_EXPORTER_SAMPLES_DIR,default=reference/samples,group=Samples,help=Root directory for retrieving and comparing raw router samples."`
	RetrieveSamples     bool   `arg:"long,env=BBOX_EXPORTER_RETRIEVE_SAMPLES,default=false,group=Samples,help=Retrieve raw API responses from the router."`
	CompareSamples      bool   `arg:"long,env=BBOX_EXPORTER_COMPARE_SAMPLES,default=false,group=Samples,help=Compare saved responses against every internal profile."`
	MetricsAddress      string `arg:"long,env=BBOX_EXPORTER_METRICS_ADDRESS,default=0.0.0.0:9100,group=HTTP,help=HTTP listener address."`
	MetricsPath         string `arg:"long,env=BBOX_EXPORTER_METRICS_PATH,default=/metrics,group=HTTP,help=Prometheus endpoint path."`
	JSONPath            string `arg:"long,env=BBOX_EXPORTER_JSON_PATH,default=/json,group=HTTP,help=JSON snapshot endpoint path."`
	AuthToken           string `arg:"long,env=BBOX_EXPORTER_AUTH_TOKEN,secret,group=HTTP,help=Bearer token for HTTP endpoints. Empty disables authentication."`
	ScrapeTimeout       string `arg:"long,env=BBOX_EXPORTER_SCRAPE_TIMEOUT,default=60s,group=Collection,help=Timeout for one router capture."`
	PollInterval        string `arg:"long,env=BBOX_EXPORTER_POLL_INTERVAL,default=60s,group=Collection,help=Periodic router capture interval."`
	IdleTimeout         string `arg:"long,env=BBOX_EXPORTER_IDLE_TIMEOUT,default=5m,group=Collection,help=Pause polling after this much endpoint inactivity."`
	DemandDriven        bool   `arg:"long,env=BBOX_EXPORTER_DEMAND_DRIVEN,default=true,group=Collection,help=Only poll while a metrics endpoint is recently requested."`
	EndpointConcurrency int    `arg:"long,env=BBOX_EXPORTER_ENDPOINT_CONCURRENCY,default=2,group=Collection,help=Maximum concurrent requests against the BBOX Router endpoints."`
	MQTTEnabled         bool   `arg:"long,env=BBOX_EXPORTER_MQTT_ENABLED,default=false,group=MQTT,help=Publish Home Assistant MQTT discovery and sensor states."`
	MQTTBroker          string `arg:"long,env=BBOX_EXPORTER_MQTT_BROKER,default=tcp://localhost:1883,group=MQTT,help=MQTT broker URL using tcp or ssl."`
	MQTTUsername        string `arg:"long,env=BBOX_EXPORTER_MQTT_USERNAME,group=MQTT,help=MQTT broker username."`
	MQTTPassword        string `arg:"long,env=BBOX_EXPORTER_MQTT_PASSWORD,secret,group=MQTT,help=MQTT broker password."`
	MQTTDeviceID        string `arg:"long,env=BBOX_EXPORTER_MQTT_DEVICE_ID,default=bbox,group=MQTT,help=Stable unique identifier for this Bbox on the MQTT broker."`
	MQTTDiscoveryPrefix string `arg:"long,env=BBOX_EXPORTER_MQTT_DISCOVERY_PREFIX,default=homeassistant,group=MQTT,help=Home Assistant MQTT discovery prefix."`
}

func (c *Config) Validate() []error {
	var errors []error

	if c.BoxPassword == "" && (!c.CompareSamples || c.RetrieveSamples) {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_BOX_PASSWORD is required unless only comparing local samples"))
	}
	if strings.TrimSpace(c.SamplesDir) == "" {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_SAMPLES_DIR must not be empty"))
	}
	boxURL, err := url.Parse(c.BoxURL)
	if err != nil || boxURL.Host == "" || (boxURL.Scheme != "http" && boxURL.Scheme != "https") {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_BOX_URL must be an absolute http or https URL"))
	} else if boxURL.User != nil {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_BOX_URL must not contain credentials"))
	}
	if c.AddressOverride != "" && net.ParseIP(c.AddressOverride) == nil {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_ADDRESS_OVERRIDE must be an IP address"))
	}
	if c.FallbackAddress != "" && net.ParseIP(c.FallbackAddress) == nil {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_FALLBACK_ADDRESS must be an IP address"))
	}
	if !validPath(c.MetricsPath) {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_METRICS_PATH must be an absolute URL path without query or fragment"))
	}
	if !validPath(c.JSONPath) {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_JSON_PATH must be an absolute URL path without query or fragment"))
	}
	if c.MetricsPath == c.JSONPath {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_METRICS_PATH and BBOX_EXPORTER_JSON_PATH must be different"))
	}
	if c.MetricsPath == "/" || c.MetricsPath == "/-/healthy" || c.MetricsPath == "/-/ready" || c.MetricsPath == "/readyz" {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_METRICS_PATH conflicts with a reserved HTTP path"))
	}
	if c.JSONPath == "/" || c.JSONPath == "/-/healthy" || c.JSONPath == "/-/ready" || c.JSONPath == "/readyz" {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_JSON_PATH conflicts with a reserved HTTP path"))
	}
	for _, char := range c.AuthToken {
		if char < 0x21 || char > 0x7e {
			errors = append(errors, fmt.Errorf("BBOX_EXPORTER_AUTH_TOKEN must contain only visible ASCII characters"))
			break
		}
	}
	_, port, addressErr := net.SplitHostPort(c.MetricsAddress)
	if addressErr != nil {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_METRICS_ADDRESS must be host:port: %w", addressErr))
	} else if portNumber, parseErr := strconv.Atoi(port); parseErr != nil || portNumber < 1 || portNumber > 65535 {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_METRICS_ADDRESS must contain a valid TCP port"))
	}
	checkDuration(c.ScrapeTimeout, "BBOX_EXPORTER_SCRAPE_TIMEOUT", true, &errors)
	checkDuration(c.PollInterval, "BBOX_EXPORTER_POLL_INTERVAL", true, &errors)
	demandDriven := c.DemandDriven && !c.MQTTEnabled
	idleTimeout := checkDuration(c.IdleTimeout, "BBOX_EXPORTER_IDLE_TIMEOUT", demandDriven, &errors)
	if demandDriven && idleTimeout <= 0 {
		if _, err := time.ParseDuration(c.IdleTimeout); err == nil {
			errors = append(errors, fmt.Errorf("BBOX_EXPORTER_IDLE_TIMEOUT must be greater than zero when demand-driven polling is enabled"))
		}
	}
	if c.EndpointConcurrency < 1 || c.EndpointConcurrency > 20 {
		errors = append(errors, fmt.Errorf("BBOX_EXPORTER_ENDPOINT_CONCURRENCY must be between 1 and 20"))
	}
	if c.MQTTEnabled {
		broker, err := url.Parse(c.MQTTBroker)
		if err != nil || broker.Hostname() == "" || broker.Port() == "" || (broker.Scheme != "tcp" && broker.Scheme != "ssl") || broker.User != nil || broker.Path != "" || broker.RawQuery != "" || broker.Fragment != "" {
			errors = append(errors, fmt.Errorf("BBOX_EXPORTER_MQTT_BROKER must be a tcp:// or ssl:// URL with host and port and no credentials"))
		} else if port, err := strconv.Atoi(broker.Port()); err != nil || port < 1 || port > 65535 {
			errors = append(errors, fmt.Errorf("BBOX_EXPORTER_MQTT_BROKER must contain a valid TCP port"))
		}
		if c.MQTTDeviceID == "" || strings.Trim(c.MQTTDeviceID, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
			errors = append(errors, fmt.Errorf("BBOX_EXPORTER_MQTT_DEVICE_ID must contain only letters, digits, underscores, or hyphens"))
		}
		if c.MQTTDiscoveryPrefix == "" || strings.ContainsAny(c.MQTTDiscoveryPrefix, "+#\x00") || strings.HasPrefix(c.MQTTDiscoveryPrefix, "/") || strings.HasSuffix(c.MQTTDiscoveryPrefix, "/") {
			errors = append(errors, fmt.Errorf("BBOX_EXPORTER_MQTT_DISCOVERY_PREFIX must be a non-empty MQTT topic prefix without wildcards"))
		}
	}
	return errors
}

func (c Config) ScrapeTimeoutDuration() time.Duration {
	return mustDuration(c.ScrapeTimeout)
}

func (c Config) PollIntervalDuration() time.Duration {
	return mustDuration(c.PollInterval)
}

func (c Config) IdleTimeoutDuration() time.Duration {
	return mustDuration(c.IdleTimeout)
}

func checkDuration(value, name string, positive bool, errors *[]error) time.Duration {
	parsed, err := time.ParseDuration(value)
	if err != nil {
		*errors = append(*errors, fmt.Errorf("%s is invalid: %w", name, err))
		return 0
	}
	if positive && parsed <= 0 {
		*errors = append(*errors, fmt.Errorf("%s must be greater than zero", name))
		return 0
	}
	return parsed
}

func validPath(path string) bool {
	return path != "" && strings.HasPrefix(path, "/") && !strings.ContainsAny(path, "?#")
}

func mustDuration(value string) time.Duration {
	parsed, _ := time.ParseDuration(value)
	return parsed
}

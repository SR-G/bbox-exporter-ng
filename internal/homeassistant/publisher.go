package homeassistant

import (
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/rs/zerolog"

	"github.com/SR-G/bbox-exporter-ng/internal/bbox"
	"github.com/SR-G/bbox-exporter-ng/internal/exporter"
)

type Config struct {
	Broker          string
	Username        string
	Password        string
	DeviceID        string
	DiscoveryPrefix string
	Version         string
	Interval        time.Duration
	CaptureTimeout  time.Duration
}

type Publisher struct {
	config    Config
	logger    zerolog.Logger
	client    mqtt.Client
	snapshots chan exporter.Snapshot
	refresh   chan bool
	done      chan struct{}
	wait      sync.WaitGroup
	closeOnce sync.Once
}

func NewPublisher(config Config, logger zerolog.Logger) *Publisher {
	p := &Publisher{
		config: config, logger: logger,
		snapshots: make(chan exporter.Snapshot, 1),
		refresh:   make(chan bool, 1),
		done:      make(chan struct{}),
	}
	options := mqtt.NewClientOptions().
		AddBroker(config.Broker).
		SetClientID("bbox-exporter-"+config.DeviceID).
		SetUsername(config.Username).
		SetPassword(config.Password).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(5*time.Second).
		SetMaxReconnectInterval(time.Minute).
		SetOrderMatters(false).
		SetWill(p.availabilityTopic(), "offline", 1, true).
		SetOnConnectHandler(func(mqtt.Client) {
			p.logger.Info().
				Str("broker", p.config.Broker).
				Str("username", p.config.Username).
				Str("password", "[REDACTED]").
				Str("device_id", p.config.DeviceID).
				Str("discovery_prefix", p.config.DiscoveryPrefix).
				Str("version", p.config.Version).
				Dur("interval", p.config.Interval).
				Dur("capture_timeout", p.config.CaptureTimeout).
				Msg("connected to MQTT broker")
			p.signalRefresh(true)
		}).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) {
			p.logger.Warn().Err(err).Msg("MQTT connection lost; reconnecting")
		}).
		SetConnectionNotificationHandler(func(_ mqtt.Client, notification mqtt.ConnectionNotification) {
			if failed, ok := notification.(mqtt.ConnectionNotificationFailed); ok {
				p.logger.Warn().Err(failed.Reason).Msg("MQTT connection attempt failed; retrying")
			}
		})
	p.client = mqtt.NewClient(options)
	return p
}

func (p *Publisher) Start() {
	p.wait.Add(1)
	go p.run()
	token := p.client.Connect()
	go func() {
		<-token.Done()
		if err := token.Error(); err != nil {
			p.logger.Error().Err(err).Msg("MQTT connection failed")
		}
	}()
}

// Publish never waits for the broker; the latest capture replaces a queued one.
func (p *Publisher) Publish(snapshot exporter.Snapshot) {
	select {
	case p.snapshots <- snapshot:
	default:
		select {
		case <-p.snapshots:
			p.logger.Warn().Msg("MQTT publisher is behind; replacing an unpublished capture")
		default:
		}
		select {
		case p.snapshots <- snapshot:
		default:
			p.logger.Warn().Msg("MQTT publisher could not queue capture")
		}
	}
}

func (p *Publisher) signalRefresh(reconnected bool) {
	select {
	case p.refresh <- reconnected:
	default:
		if reconnected {
			select {
			case <-p.refresh:
			default:
			}
			select {
			case p.refresh <- true:
			default:
			}
		}
	}
}

func (p *Publisher) run() {
	defer p.wait.Done()
	var latest *exporter.Snapshot
	var lastIdentity bbox.DeviceIdentity
	discoveryPublished := false
	for {
		select {
		case <-p.done:
			return
		case reconnected := <-p.refresh:
			if reconnected {
				discoveryPublished = false
				token := p.client.Subscribe("homeassistant/status", 0, func(_ mqtt.Client, message mqtt.Message) {
					if string(message.Payload()) == "online" {
						p.signalRefresh(false)
					}
				})
				if err := waitToken(token); err != nil {
					p.logger.Error().Err(err).Msg("could not subscribe to Home Assistant status")
				}
				p.send(p.availabilityTopic(), 1, true, []byte("online"))
			}
			if latest != nil && p.client.IsConnectionOpen() {
				discoveryPublished = p.sendDiscovery(latest.Device)
				lastIdentity = latest.Device
				if time.Since(latest.CapturedAt) <= 2*(p.config.Interval+p.config.CaptureTimeout) {
					p.sendState(*latest)
				} else {
					p.logger.Warn().Time("captured_at", latest.CapturedAt).Msg("not replaying stale MQTT state")
				}
			}
		case snapshot := <-p.snapshots:
			latest = &snapshot
			if !p.client.IsConnectionOpen() {
				continue
			}
			if !discoveryPublished || snapshot.Device != lastIdentity {
				discoveryPublished = p.sendDiscovery(snapshot.Device)
				lastIdentity = snapshot.Device
			}
			p.sendState(snapshot)
		}
	}
}

func (p *Publisher) sendDiscovery(identity bbox.DeviceIdentity) bool {
	payload, err := json.Marshal(p.discovery(identity))
	if err != nil {
		p.logger.Error().Err(err).Msg("could not encode Home Assistant discovery")
		return false
	}
	return p.send(p.config.DiscoveryPrefix+"/device/"+p.config.DeviceID+"/config", 1, true, payload)
}

func (p *Publisher) sendState(snapshot exporter.Snapshot) {
	payload, err := json.Marshal(exporter.HomeAssistantState(snapshot))
	if err != nil {
		p.logger.Error().Err(err).Msg("could not encode Home Assistant state")
		return
	}
	p.send(p.stateTopic(), 0, false, payload)
}

func (p *Publisher) send(topic string, qos byte, retain bool, payload []byte) bool {
	if err := waitToken(p.client.Publish(topic, qos, retain, payload)); err != nil {
		p.logger.Error().Err(err).Str("topic", topic).Msg("MQTT publish failed")
		return false
	}
	return true
}

func waitToken(token mqtt.Token) error {
	if !token.WaitTimeout(5 * time.Second) {
		return fmt.Errorf("MQTT operation timed out")
	}
	return token.Error()
}

func (p *Publisher) Close() {
	p.closeOnce.Do(func() {
		close(p.done)
		p.wait.Wait()
		if p.client.IsConnectionOpen() {
			p.send(p.availabilityTopic(), 1, true, []byte("offline"))
		}
		p.client.Disconnect(250)
	})
}

func (p *Publisher) stateTopic() string {
	return "bbox/" + p.config.DeviceID + "/state"
}

func (p *Publisher) availabilityTopic() string {
	return "bbox/" + p.config.DeviceID + "/availability"
}

func (p *Publisher) discovery(identity bbox.DeviceIdentity) map[string]any {
	expiry := int(math.Ceil((3 * (p.config.Interval + p.config.CaptureTimeout)).Seconds()))
	components := make(map[string]any)
	addSensor := func(id, name, class, unit, stateClass, template string) {
		sensor := map[string]any{
			"platform": "sensor", "name": name, "unique_id": p.config.DeviceID + "_" + id,
			"value_template": template, "expire_after": expiry,
		}
		if class != "" {
			sensor["device_class"] = class
		}
		if unit != "" {
			sensor["unit_of_measurement"] = unit
		}
		if stateClass != "" {
			sensor["state_class"] = stateClass
		}
		components[id] = sensor
	}
	addSensor("wan_download", "WAN download", "data_rate", "bit/s", "measurement", "{{ value_json.wan_received_bits_per_second }}")
	addSensor("wan_upload", "WAN upload", "data_rate", "bit/s", "measurement", "{{ value_json.wan_transmitted_bits_per_second }}")
	addSensor("uptime", "Uptime", "duration", "s", "measurement", "{{ value_json.uptime_seconds }}")
	addSensor("active_clients", "Active clients", "", "", "measurement", "{{ value_json.active_clients }}")
	addSensor("wifi_clients", "Wi-Fi clients", "", "", "measurement", "{{ value_json.wifi_clients }}")
	addSensor("cpu_usage", "CPU usage", "", "%", "measurement", "{{ value_json.cpu_usage_percent }}")
	addSensor("temperature", "Temperature", "temperature", "°C", "measurement", "{{ value_json.main_temperature_celsius }}")
	addSensor("last_capture", "Last capture", "timestamp", "", "", "{{ value_json.captured_at }}")
	components["capture_health"] = map[string]any{
		"platform": "binary_sensor", "name": "Collection healthy",
		"unique_id": p.config.DeviceID + "_capture_health", "entity_category": "diagnostic",
		"value_template": "{{ 'ON' if value_json.up else 'OFF' }}", "expire_after": expiry,
	}
	device := map[string]any{"identifiers": []string{p.config.DeviceID}, "name": "Bbox"}
	if identity.Manufacturer != "" {
		device["manufacturer"] = identity.Manufacturer
	}
	if identity.Model != "" {
		device["model"] = identity.Model
	}
	if identity.Firmware != "" {
		device["sw_version"] = identity.Firmware
	}
	return map[string]any{
		"device":             device,
		"origin":             map[string]any{"name": "bbox-exporter-ng", "sw_version": p.config.Version},
		"components":         components,
		"state_topic":        p.stateTopic(),
		"availability_topic": p.availabilityTopic(),
	}
}

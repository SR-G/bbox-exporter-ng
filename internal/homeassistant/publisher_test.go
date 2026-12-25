package homeassistant

import (
	"encoding/json"
	"net"
	"os/exec"
	"strconv"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/rs/zerolog"

	"github.com/SR-G/bbox-exporter-ng/internal/bbox"
	"github.com/SR-G/bbox-exporter-ng/internal/exporter"
)

type receivedMessage struct {
	topic   string
	payload []byte
}

type logMessages chan []byte

func (l logMessages) Write(data []byte) (int, error) {
	l <- append([]byte(nil), data...)
	return len(data), nil
}

func TestPublisherDiscoveryCapturesAndReconnect(t *testing.T) {
	binary, err := exec.LookPath("mosquitto")
	if err != nil {
		t.Skip("mosquitto is not installed")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))

	startBroker := func() *exec.Cmd {
		t.Helper()
		cmd := exec.Command(binary, "-p", strconv.Itoa(port))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			connection, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
			if err == nil {
				connection.Close()
				return cmd
			}
			time.Sleep(20 * time.Millisecond)
		}
		cmd.Process.Kill()
		cmd.Wait()
		t.Fatal("broker did not start")
		return nil
	}
	stopBroker := func(cmd *exec.Cmd) {
		t.Helper()
		if err := cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		cmd.Wait()
	}
	broker := startBroker()
	t.Cleanup(func() {
		if broker != nil {
			stopBroker(broker)
		}
	})
	messages := make(chan receivedMessage, 64)
	observer := func(id string) mqtt.Client {
		t.Helper()
		client := mqtt.NewClient(mqtt.NewClientOptions().AddBroker("tcp://" + address).SetClientID(id))
		if err := waitToken(client.Connect()); err != nil {
			t.Fatal(err)
		}
		if err := waitToken(client.Subscribe("#", 0, func(_ mqtt.Client, message mqtt.Message) {
			messages <- receivedMessage{topic: message.Topic(), payload: append([]byte(nil), message.Payload()...)}
		})); err != nil {
			t.Fatal(err)
		}
		return client
	}
	next := func(topic string, predicate func([]byte) bool) []byte {
		t.Helper()
		timer := time.NewTimer(12 * time.Second)
		defer timer.Stop()
		for {
			select {
			case message := <-messages:
				if message.topic == topic && predicate(message.payload) {
					return message.payload
				}
			case <-timer.C:
				t.Fatalf("timed out waiting for %s", topic)
			}
		}
	}
	anyPayload := func([]byte) bool { return true }
	client := observer("test-observer")
	logs := make(logMessages, 32)
	publisher := NewPublisher(Config{
		Broker: "tcp://" + address, DeviceID: "test_bbox", DiscoveryPrefix: "homeassistant",
		Username: "test-user", Password: "test-password",
		Version: "test", Interval: time.Second, CaptureTimeout: time.Second,
	}, zerolog.New(logs))
	publisher.Start()
	t.Cleanup(publisher.Close)
	publisher.Publish(exporter.Snapshot{
		CapturedAt: time.Now().UTC(), Up: true, Profile: "sagemcom-fast5688b-25.1.22",
		Device:  bbox.DeviceIdentity{Model: "F@st5688b"},
		Metrics: []bbox.MetricSample{{Name: "bbox_wan_received_bandwidth_bits_per_second", Value: 123}},
	})
	discovery := next("homeassistant/device/test_bbox/config", anyPayload)
	select {
	case line := <-logs:
		var event map[string]any
		if err := json.Unmarshal(line, &event); err != nil {
			t.Fatal(err)
		}
		if event["message"] != "connected to MQTT broker" || event["broker"] != "tcp://"+address {
			t.Fatalf("unexpected connection log: %s", line)
		}
		if event["username"] != "test-user" || event["password"] != "[REDACTED]" ||
			event["device_id"] != "test_bbox" || event["discovery_prefix"] != "homeassistant" ||
			event["version"] != "test" || event["interval"] != float64(1000) || event["capture_timeout"] != float64(1000) {
			t.Fatalf("missing or unsafe connection properties: %s", line)
		}
	case <-time.After(time.Second):
		t.Fatal("missing MQTT connection log")
	}
	var config map[string]any
	if err := json.Unmarshal(discovery, &config); err != nil {
		t.Fatal(err)
	}
	if config["state_topic"] != "bbox/test_bbox/state" || config["availability_topic"] != "bbox/test_bbox/availability" || len(config["components"].(map[string]any)) != 9 {
		t.Fatalf("unexpected discovery: %s", discovery)
	}
	stateHas := func(value float64) func([]byte) bool {
		return func(payload []byte) bool {
			var state map[string]any
			return json.Unmarshal(payload, &state) == nil && state["wan_received_bits_per_second"] == value
		}
	}
	next("bbox/test_bbox/state", stateHas(123))
	publisher.Publish(exporter.Snapshot{
		CapturedAt: time.Now().UTC(),
		Metrics:    []bbox.MetricSample{{Name: "bbox_wan_received_bandwidth_bits_per_second", Value: 456}},
	})
	next("bbox/test_bbox/state", stateHas(456))
	if err := waitToken(client.Publish("homeassistant/status", 0, false, "online")); err != nil {
		t.Fatal(err)
	}
	next("homeassistant/device/test_bbox/config", anyPayload)
	next("bbox/test_bbox/state", stateHas(456))

	client.Disconnect(100)
	stopBroker(broker)
	broker = nil
	deadline := time.Now().Add(5 * time.Second)
	for publisher.client.IsConnectionOpen() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if publisher.client.IsConnectionOpen() {
		t.Fatal("publisher did not detect broker loss")
	}
	publisher.Publish(exporter.Snapshot{CapturedAt: time.Now().UTC()})
	broker = startBroker()
	client = observer("test-observer-reconnected")
	defer client.Disconnect(100)
	next("bbox/test_bbox/availability", func(payload []byte) bool { return string(payload) == "online" })
	next("homeassistant/device/test_bbox/config", anyPayload)
	publisher.Publish(exporter.Snapshot{
		CapturedAt: time.Now().UTC(),
		Metrics:    []bbox.MetricSample{{Name: "bbox_wan_received_bandwidth_bits_per_second", Value: 789}},
	})
	next("bbox/test_bbox/state", stateHas(789))
	publisher.Close()
	next("bbox/test_bbox/availability", func(payload []byte) bool { return string(payload) == "offline" })
}

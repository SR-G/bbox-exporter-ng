package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

func TestMQTTStartsAndContinuesWithoutHTTPRequests(t *testing.T) {
	if os.Getenv("BBOX_TEST_CHILD") == "1" {
		os.Args = []string{"bbox-exporter-ng", "--mqtt-enabled"}
		if err := run(); err != nil {
			t.Fatal(err)
		}
		return
	}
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
	httpListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	httpAddress := httpListener.Addr().String()
	httpListener.Close()
	broker := exec.Command(binary, "-p", strconv.Itoa(port))
	if err := broker.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		broker.Process.Kill()
		broker.Wait()
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		connection, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			connection.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("broker did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("{}"))
	}))
	defer router.Close()
	states := make(chan time.Time, 20)
	observer := mqtt.NewClient(mqtt.NewClientOptions().AddBroker("tcp://" + address).SetClientID("app-test-observer"))
	if token := observer.Connect(); !token.WaitTimeout(5*time.Second) || token.Error() != nil {
		t.Fatal("observer failed to connect")
	}
	defer observer.Disconnect(100)
	token := observer.Subscribe("bbox/app_test/state", 0, func(_ mqtt.Client, message mqtt.Message) {
		var state struct {
			CapturedAt time.Time `json:"captured_at"`
		}
		if json.Unmarshal(message.Payload(), &state) == nil {
			states <- state.CapturedAt
		}
	})
	if !token.WaitTimeout(5*time.Second) || token.Error() != nil {
		t.Fatal("observer failed to subscribe")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(executable, "-test.run=^TestMQTTStartsAndContinuesWithoutHTTPRequests$")
	child.Env = []string{
		"PATH=" + os.Getenv("PATH"), "BBOX_TEST_CHILD=1",
		"BBOX_EXPORTER_BOX_URL=" + router.URL, "BBOX_EXPORTER_BOX_PASSWORD=example",
		"BBOX_EXPORTER_PROFILE=sagemcom-fast5688b-25.1.22",
		"BBOX_EXPORTER_METRICS_ADDRESS=" + httpAddress, "BBOX_EXPORTER_MQTT_BROKER=tcp://" + address,
		"BBOX_EXPORTER_MQTT_DEVICE_ID=app_test", "BBOX_EXPORTER_POLL_INTERVAL=50ms",
		"BBOX_EXPORTER_IDLE_TIMEOUT=10ms", "BBOX_EXPORTER_SCRAPE_TIMEOUT=1s",
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		child.Process.Kill()
		child.Wait()
	})
	var previous time.Time
	for range 4 {
		select {
		case capturedAt := <-states:
			if !capturedAt.After(previous) {
				t.Fatalf("capture was not fresh: %s after %s", capturedAt, previous)
			}
			previous = capturedAt
		case <-time.After(5 * time.Second):
			t.Fatal("MQTT publication stopped without HTTP requests")
		}
	}
	response, err := http.Get("http://" + httpAddress + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("HTTP server returned status %d", response.StatusCode)
	}
	if err := child.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
}

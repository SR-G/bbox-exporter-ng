package bbox

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCaptureAuthenticatesOnceAndRetriesExpiredSession(t *testing.T) {
	var logins atomic.Int32
	var requests atomic.Int32
	var expired atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == API_PREFIX+"/login" {
			_ = request.ParseForm()
			if request.Form.Get("password") != "test-secret" || request.Form.Get("remember") != "1" {
				http.Error(writer, "bad login", http.StatusUnauthorized)
				return
			}
			version := logins.Add(1)
			http.SetCookie(writer, &http.Cookie{Name: "session", Value: fmt.Sprint(version), Path: "/"})
			writer.WriteHeader(http.StatusOK)
			_, _ = writer.Write([]byte("{}"))
			return
		}

		requests.Add(1)
		cookie, err := request.Cookie("session")
		if err != nil {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		if request.URL.Path == API_PREFIX+"/device/cpu" && expired.CompareAndSwap(false, true) {
			http.Error(writer, "expired", http.StatusUnauthorized)
			return
		}
		if cookie.Value != fmt.Sprint(logins.Load()) {
			http.Error(writer, "expired", http.StatusUnauthorized)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte("[]"))
	}))
	defer server.Close()

	client, err := NewClient(ClientConfig{
		BaseURL:        server.URL,
		Password:       "test-secret",
		TLSInsecure:    true,
		RequestTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	result := client.Capture(context.Background(), 3)
	if len(result.Responses) != len(METRIC_ENDPOINTS) {
		t.Fatalf("got %d successful responses, want %d", len(result.Responses), len(METRIC_ENDPOINTS))
	}
	if got := logins.Load(); got != 2 {
		t.Fatalf("got %d logins, want initial login plus one refresh", got)
	}
	if got := requests.Load(); got < int32(len(METRIC_ENDPOINTS)+1) {
		t.Fatalf("got %d API requests, want all endpoints plus at least one retry", got)
	}
	for _, status := range result.Endpoints {
		if !status.Up {
			t.Errorf("endpoint %q failed: %s", status.Name, status.Error)
		}
	}
}

func TestNewClientRejectsInvalidDialIP(t *testing.T) {
	_, err := NewClient(ClientConfig{
		BaseURL:  "https://bbox.example",
		Password: "test-secret",
		DialIP:   "not-an-ip",
	})
	if err == nil || !strings.Contains(err.Error(), "IP address") {
		t.Fatalf("expected invalid dial IP error, got %v", err)
	}
}

func TestCaptureSamplesIncludesTheWireless7Endpoint(t *testing.T) {
	var wireless7Requested atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == API_PREFIX+"/login" {
			http.SetCookie(writer, &http.Cookie{Name: "session", Value: "test-session", Path: "/"})
			writer.WriteHeader(http.StatusOK)
			_, _ = writer.Write([]byte("{}"))
			return
		}
		if request.URL.Path == API_PREFIX+"/wireless/7" {
			wireless7Requested.Store(true)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"wireless":{}}`))
	}))
	defer server.Close()

	client, err := NewClient(ClientConfig{BaseURL: server.URL, Password: "test-secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	result := client.CaptureSamples(context.Background(), 1)
	if !wireless7Requested.Load() {
		t.Fatal("wireless/7 endpoint was not requested")
	}
	if _, ok := result.Responses["wireless_7"]; !ok {
		t.Fatalf("response was not stored under the endpoint name: %+v", result)
	}
	if len(result.Endpoints) != len(SAMPLE_ENDPOINTS) {
		t.Fatalf("got %d endpoint statuses, want %d", len(result.Endpoints), len(SAMPLE_ENDPOINTS))
	}
	for _, endpoint := range result.Endpoints {
		if !endpoint.Up {
			t.Fatalf("endpoint %q failed: %s", endpoint.Name, endpoint.Error)
		}
	}
}

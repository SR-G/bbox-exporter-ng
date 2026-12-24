package exporter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog"
)

func TestHTTPAuthenticationAndHealthcheck(t *testing.T) {
	for _, token := range []string{"", "test-token"} {
		t.Run("token="+token, func(t *testing.T) {
			var captures atomic.Int32
			store := NewStore()
			poller := NewPoller(context.Background(), store, func(context.Context) Snapshot {
				captures.Add(1)
				return Snapshot{CapturedAt: time.Now(), Up: true}
			}, PollerConfig{
				Interval: time.Hour, IdleTimeout: time.Hour,
				CaptureTimeout: time.Second, DemandDriven: true,
			}, zerolog.Nop())
			defer poller.Close()
			handler := NewHTTPServer(poller, store, prometheus.NewRegistry(), HTTPConfig{
				MetricsPath: "/custom-metrics", JSONPath: "/custom-json", AuthToken: token,
			}, zerolog.Nop()).Handler()

			request := func(method, path string, headers ...string) *httptest.ResponseRecorder {
				t.Helper()
				req := httptest.NewRequest(method, path, nil)
				for _, header := range headers {
					req.Header.Add("Authorization", header)
				}
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, req)
				return response
			}

			for _, method := range []string{http.MethodGet, http.MethodHead} {
				response := request(method, "/readyz")
				if response.Code != http.StatusOK {
					t.Fatalf("%s /readyz: got %d", method, response.Code)
				}
				if token != "" && request(method, "/readyz", "Bearer wrong").Code != http.StatusOK {
					t.Fatalf("%s /readyz rejected invalid credentials", method)
				}
			}
			if got := captures.Load(); got != 0 {
				t.Fatalf("healthcheck triggered %d captures", got)
			}

			if token != "" {
				for _, path := range []string{"/", "/custom-metrics", "/custom-json", "/custom-json?view=summary", "/-/healthy", "/-/ready", "/unknown"} {
					for _, headers := range [][]string{nil, {"Bearer wrong"}, {"Basic test-token"}, {"Bearer test-token extra"}, {"Bearer test-token", "Bearer test-token"}} {
						response := request(http.MethodGet, path, headers...)
						if response.Code != http.StatusUnauthorized || response.Header().Get("WWW-Authenticate") != "Bearer" {
							t.Fatalf("GET %s with %q: got %d, challenge %q", path, headers, response.Code, response.Header().Get("WWW-Authenticate"))
						}
					}
				}
				if got := captures.Load(); got != 0 {
					t.Fatalf("unauthorized requests triggered %d captures", got)
				}
			}

			var authorization []string
			if token != "" {
				authorization = []string{"bearer " + token}
			}
			if response := request(http.MethodGet, "/-/ready", authorization...); response.Code != http.StatusServiceUnavailable {
				t.Fatalf("GET /-/ready before capture: got %d", response.Code)
			}
			for _, path := range []string{"/", "/custom-metrics", "/custom-json", "/custom-json?view=summary", "/-/healthy", "/-/ready"} {
				response := request(http.MethodGet, path, authorization...)
				if response.Code != http.StatusOK {
					t.Fatalf("authorized GET %s: got %d: %s", path, response.Code, response.Body.String())
				}
				if strings.Contains(response.Body.String(), "test-token") {
					t.Fatalf("response leaked token for %s", path)
				}
			}
			for _, path := range []string{"/custom-metrics", "/custom-json", "/custom-json?view=summary"} {
				if response := request(http.MethodHead, path, authorization...); response.Code != http.StatusOK {
					t.Fatalf("HEAD %s: got %d", path, response.Code)
				}
			}
			if got := captures.Load(); got != 1 {
				t.Fatalf("got %d captures, want 1", got)
			}
		})
	}
}

package exporter

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestPollerCoalescesInitialRequests(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	store := NewStore()
	poller := NewPoller(context.Background(), store, func(context.Context) Snapshot {
		calls.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return Snapshot{CapturedAt: time.Now().UTC(), Up: true, Profile: "test"}
	}, PollerConfig{
		Interval:       time.Hour,
		CaptureTimeout: time.Second,
		DemandDriven:   true,
		IdleTimeout:    time.Hour,
	}, zerolog.Nop())
	defer poller.Close()

	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := poller.Request(context.Background())
			results <- err
		}()
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("initial capture did not start")
	}
	time.Sleep(10 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("got %d captures for concurrent initial requests, want 1", got)
	}
	close(release)
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(time.Second):
			t.Fatal("request did not receive the shared capture")
		}
	}
	first, err := poller.Request(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	first.Metrics[0].Name = "changed"
	second, err := poller.Request(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if second.Metrics[0].Name == "changed" {
		t.Fatal("mutating a returned snapshot changed the published snapshot")
	}
}

func TestPollerWaitsForFreshCaptureAfterIdle(t *testing.T) {
	var calls atomic.Int32
	var logs bytes.Buffer
	store := NewStore()
	poller := NewPoller(context.Background(), store, func(context.Context) Snapshot {
		count := calls.Add(1)
		return Snapshot{
			CapturedAt: time.Now().UTC(),
			Up:         true,
			Profile:    strconv.Itoa(int(count)),
		}
	}, PollerConfig{
		Interval:       time.Hour,
		IdleTimeout:    30 * time.Millisecond,
		CaptureTimeout: time.Second,
		DemandDriven:   true,
	}, zerolog.New(&logs).Level(zerolog.InfoLevel))
	defer poller.Close()

	first, err := poller.Request(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	second, err := poller.Request(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.Profile == second.Profile {
		t.Fatalf("request after idle reused old capture %q", second.Profile)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("got %d captures, want fresh capture after idle", got)
	}
	if count := strings.Count(logs.String(), "Bbox polling resumed after idle timeout; starting a fresh capture"); count != 1 {
		t.Fatalf("got %d idle-resume log messages, want 1; logs: %s", count, logs.String())
	}
}

func TestPollerContinuesPollingWhenDemandDrivenIsDisabled(t *testing.T) {
	captures := make(chan struct{}, 4)
	store := NewStore()
	poller := NewPoller(context.Background(), store, func(context.Context) Snapshot {
		captures <- struct{}{}
		return Snapshot{CapturedAt: time.Now().UTC(), Up: true}
	}, PollerConfig{
		Interval:       10 * time.Millisecond,
		IdleTimeout:    15 * time.Millisecond,
		CaptureTimeout: time.Second,
		DemandDriven:   false,
	}, zerolog.Nop())
	defer poller.Close()

	if _, err := poller.Request(context.Background()); err != nil {
		t.Fatal(err)
	}

	select {
	case <-captures:
	case <-time.After(time.Second):
		t.Fatal("periodic capture did not run")
	}
}

func TestPollerPublishesEveryCaptureWithoutRequests(t *testing.T) {
	published := make(chan Snapshot, 10)
	poller := NewPoller(context.Background(), NewStore(), func(context.Context) Snapshot {
		return Snapshot{CapturedAt: time.Now().UTC(), Up: true}
	}, PollerConfig{
		Interval: 10 * time.Millisecond, IdleTimeout: 5 * time.Millisecond,
		CaptureTimeout: time.Second, DemandDriven: false,
		OnCapture: func(snapshot Snapshot) { published <- snapshot },
	}, zerolog.Nop())
	defer poller.Close()
	if _, err := poller.Request(context.Background()); err != nil {
		t.Fatal(err)
	}
	var previous time.Time
	for range 3 {
		select {
		case snapshot := <-published:
			if !snapshot.CapturedAt.After(previous) || len(snapshot.Metrics) == 0 {
				t.Fatalf("callback did not receive a new stored snapshot: %+v", snapshot)
			}
			previous = snapshot.CapturedAt
		case <-time.After(time.Second):
			t.Fatal("periodic publication stopped")
		}
	}
}

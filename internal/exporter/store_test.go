package exporter

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/SR-G/bbox-exporter-ng/internal/bbox"
	"github.com/rs/zerolog"
)

func TestCurrentExportsLastCollectionTimestamp(t *testing.T) {
	capturedAt := time.Date(2026, 12, 21, 22, 0, 0, 0, time.UTC)
	store := NewStore()
	store.Publish(Snapshot{CapturedAt: capturedAt, Up: true})

	snapshot := store.Current()
	for _, metric := range snapshot.Metrics {
		if metric.Name == "bbox_exporter_last_collect_timestamp_seconds" {
			if got, want := metric.Value, float64(capturedAt.Unix()); got != want {
				t.Fatalf("last collection timestamp = %v, want %v", got, want)
			}
			return
		}
	}
	t.Fatal("snapshot is missing bbox_exporter_last_collect_timestamp_seconds")
}

func TestPublishedSnapshotIsolation(t *testing.T) {
	store := NewStore()
	input := Snapshot{
		Up:        true,
		Endpoints: []bbox.EndpointStatus{{Name: "z", Up: true}, {Name: "a", Up: true}},
		Metrics:   []bbox.MetricSample{{Name: "bbox_device_cpu", Labels: map[string]string{"mode": "idle"}, Value: 12}},
		Warnings:  []string{"original"},
	}
	store.Publish(input)
	previous := store.currentSnapshot()
	input.Metrics[0].Labels["mode"] = "changed"
	input.Endpoints[0].Name = "changed"
	input.Warnings[0] = "changed"

	copy := store.Current()
	copy.Warnings[0] = "changed"
	for _, sample := range copy.Metrics {
		if sample.Name == "bbox_device_cpu" {
			sample.Labels["mode"] = "changed"
		}
	}

	store.SetEndpoint("a", false, time.Second, "failed")
	current := store.Current()
	if len(current.Endpoints) != 2 || current.Endpoints[0].Name != "a" || current.Endpoints[0].Up || current.Endpoints[1].Name != "z" {
		t.Fatalf("endpoint states = %+v", current.Endpoints)
	}
	if !previous.Endpoints[0].Up || previous.Warnings[0] != "original" {
		t.Fatalf("previous snapshot changed: %+v", previous)
	}
	found := false
	for _, sample := range current.Metrics {
		if sample.Name == "bbox_device_cpu" {
			if sample.Labels["mode"] != "idle" || sample.Value != 12 {
				t.Fatalf("published sample changed: %+v", sample)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("published sample missing")
	}
	store.Publish(Snapshot{Up: false, Endpoints: []bbox.EndpointStatus{{Name: "z", Up: false}}})
	if !previous.Up || !previous.Endpoints[0].Up || previous.Metrics[0].Labels["mode"] != "idle" {
		t.Fatalf("previous snapshot changed after publishing: %+v", previous)
	}
	current = store.Current()
	if current.CollectErrorsTotal != 1 || len(current.Endpoints) != 2 || current.Endpoints[1].Up {
		t.Fatalf("new snapshot did not preserve endpoint states and error count: %+v", current)
	}
}

func TestCollectorUsesOneSnapshotDuringConcurrentPublish(t *testing.T) {
	store := NewStore()
	publish := func(value float64) {
		store.Publish(Snapshot{Up: true, Metrics: []bbox.MetricSample{
			{Name: "bbox_device_status", Value: value},
			{Name: "bbox_device_uptime_seconds", Value: value},
		}})
	}
	publish(0)
	_, registry, err := NewCollector(store, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}

	var writers sync.WaitGroup
	writers.Add(1)
	go func() {
		defer writers.Done()
		for i := range 200 {
			publish(float64(i % 2))
		}
	}()
	defer writers.Wait()
	for range 200 {
		families, err := registry.Gather()
		if err != nil {
			t.Fatal(err)
		}
		values := make(map[string]float64)
		for _, family := range families {
			if name := family.GetName(); name == "bbox_device_status" || name == "bbox_device_uptime_seconds" {
				values[name] = family.Metric[0].GetGauge().GetValue()
			}
		}
		if len(values) != 2 || values["bbox_device_status"] != values["bbox_device_uptime_seconds"] {
			t.Fatalf("inconsistent scrape: %v", values)
		}
	}
}

var benchmarkSnapshot Snapshot

func BenchmarkStoreSnapshotRead(b *testing.B) {
	store := NewStore()
	snapshot := Snapshot{Up: true}
	for i := range 200 {
		snapshot.Metrics = append(snapshot.Metrics, bbox.MetricSample{
			Name: "bbox_host_active", Labels: map[string]string{"id": fmt.Sprint(i), "hostname": "host"}, Value: 1,
		})
	}
	store.Publish(snapshot)
	for _, test := range []struct {
		name string
		read func() Snapshot
	}{
		{name: "shared", read: store.currentSnapshot},
		{name: "defensive-copy", read: store.Current},
	} {
		b.Run(test.name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				benchmarkSnapshot = test.read()
			}
		})
	}
}

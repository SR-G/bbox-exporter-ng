package exporter

import (
	"sort"
	"sync"
	"time"

	"github.com/SR-G/bbox-exporter-ng/internal/bbox"
)

type Snapshot struct {
	CapturedAt             time.Time                   `json:"captured_at"`
	DurationSeconds        float64                     `json:"duration_seconds"`
	Up                     bool                        `json:"up"`
	Profile                string                      `json:"profile"`
	ProfileSelectionStatus bbox.ProfileSelectionStatus `json:"profile_selection_status"`
	Device                 bbox.DeviceIdentity         `json:"device"`
	Endpoints              []bbox.EndpointStatus       `json:"endpoints"`
	Metrics                []bbox.MetricSample         `json:"metrics"`
	Warnings               []string                    `json:"warnings,omitempty"`
	Errors                 []string                    `json:"errors,omitempty"`
	CollectErrorsTotal     uint64                      `json:"collect_errors_total"`
	hostsListAvailable     bool
	cpuUsagePercent        *float64
}

type Store struct {
	mu             sync.RWMutex
	latest         *Snapshot
	current        Snapshot
	collectErrors  uint64
	endpointStates map[string]bbox.EndpointStatus
}

func NewStore() *Store {
	store := &Store{
		endpointStates: make(map[string]bbox.EndpointStatus),
	}
	store.updateCurrent()
	return store
}

func (s *Store) Publish(snapshot Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot = cloneSnapshot(snapshot)
	if s.latest != nil {
		snapshot.cpuUsagePercent = cpuUsage(*s.latest, snapshot)
	}
	if !snapshot.Up {
		s.collectErrors++
	}
	s.latest = &snapshot
	for _, endpoint := range snapshot.Endpoints {
		s.endpointStates[endpoint.Name] = endpoint
	}
	s.updateCurrent()
}

func (s *Store) Current() Snapshot {
	return cloneSnapshot(s.currentSnapshot())
}

// Published snapshots are immutable; internal readers must not modify them.
func (s *Store) currentSnapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

func (s *Store) updateCurrent() {
	var snapshot Snapshot
	if s.latest != nil {
		snapshot = *s.latest
	}
	snapshot.CollectErrorsTotal = s.collectErrors
	snapshot.Endpoints = make([]bbox.EndpointStatus, 0, len(s.endpointStates))
	for _, endpoint := range s.endpointStates {
		snapshot.Endpoints = append(snapshot.Endpoints, endpoint)
	}
	sort.Slice(snapshot.Endpoints, func(i, j int) bool {
		return snapshot.Endpoints[i].Name < snapshot.Endpoints[j].Name
	})
	metrics := make([]bbox.MetricSample, len(snapshot.Metrics), len(snapshot.Metrics)+4+len(snapshot.Endpoints))
	copy(metrics, snapshot.Metrics)
	snapshot.Metrics = append(metrics,
		bbox.MetricSample{Name: "bbox_up", Value: boolValue(snapshot.Up)},
		bbox.MetricSample{Name: "bbox_exporter_collect_duration_seconds", Value: snapshot.DurationSeconds},
		bbox.MetricSample{Name: "bbox_exporter_collect_errors_total", Value: float64(snapshot.CollectErrorsTotal)},
	)
	if !snapshot.CapturedAt.IsZero() {
		snapshot.Metrics = append(snapshot.Metrics, bbox.MetricSample{
			Name:  "bbox_exporter_last_collect_timestamp_seconds",
			Value: float64(snapshot.CapturedAt.Unix()),
		})
	}
	for _, endpoint := range snapshot.Endpoints {
		snapshot.Metrics = append(snapshot.Metrics, bbox.MetricSample{
			Name:   "bbox_endpoint_up",
			Labels: map[string]string{"endpoint": endpoint.Name},
			Value:  boolValue(endpoint.Up),
		})
	}
	sort.Slice(snapshot.Metrics, func(i, j int) bool {
		if snapshot.Metrics[i].Name != snapshot.Metrics[j].Name {
			return snapshot.Metrics[i].Name < snapshot.Metrics[j].Name
		}
		return metricLabelsKey(snapshot.Metrics[i].Labels) < metricLabelsKey(snapshot.Metrics[j].Labels)
	})
	s.current = snapshot
}

func (s *Store) HasSnapshot() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.latest != nil
}

func (s *Store) SetEndpoint(endpoint string, up bool, duration time.Duration, errText string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endpointStates[endpoint] = bbox.EndpointStatus{
		Name:            endpoint,
		Up:              up,
		DurationSeconds: duration.Seconds(),
		Error:           errText,
	}
	s.updateCurrent()
}

func cloneSnapshot(source Snapshot) Snapshot {
	result := source
	if source.Endpoints != nil {
		result.Endpoints = append(make([]bbox.EndpointStatus, 0, len(source.Endpoints)), source.Endpoints...)
	}
	result.Metrics = make([]bbox.MetricSample, len(source.Metrics))
	for index, sample := range source.Metrics {
		result.Metrics[index] = sample
		if sample.Labels != nil {
			result.Metrics[index].Labels = make(map[string]string, len(sample.Labels))
			for name, value := range sample.Labels {
				result.Metrics[index].Labels[name] = value
			}
		}
	}
	result.Warnings = append([]string(nil), source.Warnings...)
	result.Errors = append([]string(nil), source.Errors...)
	if source.cpuUsagePercent != nil {
		value := *source.cpuUsagePercent
		result.cpuUsagePercent = &value
	}
	return result
}

func boolValue(value bool) float64 {
	if value {
		return 1
	}
	return 0
}

func metricLabelsKey(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := ""
	for _, key := range keys {
		result += key + "=" + labels[key] + "\x00"
	}
	return result
}

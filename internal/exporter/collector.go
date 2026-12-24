package exporter

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog"

	"github.com/SR-G/bbox-exporter-ng/internal/bbox"
)

type Collector struct {
	store       *Store
	logger      zerolog.Logger
	definitions map[string]bbox.MetricDefinition
	descriptors map[string]*prometheus.Desc
}

func NewCollector(store *Store, logger zerolog.Logger) (*Collector, *prometheus.Registry, error) {
	collector := &Collector{
		store:       store,
		logger:      logger,
		definitions: bbox.METRIC_DEFINITION_BY_NAME,
		descriptors: make(map[string]*prometheus.Desc, len(bbox.METRIC_DEFINITIONS)),
	}
	for _, definition := range bbox.METRIC_DEFINITIONS {
		collector.descriptors[definition.Name] = prometheus.NewDesc(
			definition.Name,
			definition.Help,
			definition.Labels,
			nil,
		)
	}
	registry := prometheus.NewRegistry()
	if err := registry.Register(collector); err != nil {
		return nil, nil, err
	}
	return collector, registry, nil
}

func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	for _, definition := range bbox.METRIC_DEFINITIONS {
		ch <- c.descriptors[definition.Name]
	}
}

func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	snapshot := c.store.currentSnapshot()
	for _, sample := range snapshot.Metrics {
		definition, ok := c.definitions[sample.Name]
		if !ok {
			c.logger.Error().Str("metric", sample.Name).Msg("ignoring undefined metric sample")
			continue
		}
		labelValues := make([]string, len(definition.Labels))
		for index, labelName := range definition.Labels {
			value, exists := sample.Labels[labelName]
			if !exists {
				c.logger.Error().Str("metric", sample.Name).Str("label", labelName).Msg("ignoring metric sample with missing label")
				labelValues = nil
				break
			}
			labelValues[index] = value
		}
		if labelValues == nil {
			continue
		}
		valueType := prometheus.GaugeValue
		if definition.Kind == bbox.METRIC_COUNTER {
			valueType = prometheus.CounterValue
		}
		metric, err := prometheus.NewConstMetric(c.descriptors[sample.Name], valueType, sample.Value, labelValues...)
		if err != nil {
			c.logger.Error().Err(err).Str("metric", sample.Name).Msg("could not create Prometheus metric")
			continue
		}
		ch <- metric
	}
}

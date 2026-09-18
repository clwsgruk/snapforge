package telemetry

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// ObservationSample describes a consistent authoritative inventory/cache read.
// Partial is a subset of Observed; absent inventory/observations have zero times.
type ObservationSample struct {
	InventoryAvailable   bool
	Monitored            int
	Observed             int
	Missing              int
	Partial              int
	InventoryCollectedAt time.Time
	OldestCollectedAt    time.Time
	NewestCollectedAt    time.Time
}

// ObservationSource supplies uncapped coverage and cooperates with cancellation.
// Corrupt selected evidence fails the whole sample; missing inventory is valid.
type ObservationSource interface {
	ObservationSample(context.Context) (ObservationSample, error)
}

// ObservationCollector samples durable coverage without retaining stale gauges.
// Each collection has a two-second cooperative context budget including waiting
// for ownership. SQLite initialization/busy handling can delay return beyond it;
// expired samples emit failure only. Instances serialize independently.
type ObservationCollector struct {
	source        ObservationSource
	owner         chan struct{}
	budget        time.Duration
	success       *prometheus.Desc
	available     *prometheus.Desc
	repositories  *prometheus.Desc
	inventoryTime *prometheus.Desc
	oldestTime    *prometheus.Desc
	newestTime    *prometheus.Desc
	sampleTime    *prometheus.Desc
}

// NewObservationCollector registers a scrape-time collector in m's registry.
// m must be non-nil. Call once per registry. Construction does not read the source.
func NewObservationCollector(m *Metrics, source ObservationSource) *ObservationCollector {
	c := &ObservationCollector{
		source:        source,
		owner:         make(chan struct{}, 1),
		budget:        2 * time.Second,
		success:       prometheus.NewDesc("snapforge_observation_sample_success", "Whether the current observation coverage sample completed successfully.", nil, nil),
		available:     prometheus.NewDesc("snapforge_observation_inventory_available", "Whether current repository inventory exists in a successful sample.", nil, nil),
		repositories:  prometheus.NewDesc("snapforge_observation_repositories", "Unique inventory coverage; partial is a subset of observed.", []string{"state"}, nil),
		inventoryTime: prometheus.NewDesc("snapforge_observation_inventory_collected_unixtime", "Collection time of current repository inventory.", nil, nil),
		oldestTime:    prometheus.NewDesc("snapforge_observation_oldest_collected_unixtime", "Oldest collection time among observed monitored repositories.", nil, nil),
		newestTime:    prometheus.NewDesc("snapforge_observation_newest_collected_unixtime", "Newest collection time among observed monitored repositories; does not imply complete coverage.", nil, nil),
		sampleTime:    prometheus.NewDesc("snapforge_observation_sample_unixtime", "Completion time of the current successful coverage sample.", nil, nil),
	}
	m.registry.MustRegister(c)

	return c
}

// Describe supplies the bounded observation metric dictionary.
func (c *ObservationCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range []*prometheus.Desc{c.success, c.available, c.repositories, c.inventoryTime, c.oldestTime, c.newestTime, c.sampleTime} {
		ch <- desc
	}
}

// Collect emits only sample_success=0 on read, projection or deadline failure.
func (c *ObservationCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), c.budget)
	defer cancel()

	select {
	case c.owner <- struct{}{}:
		defer func() { <-c.owner }()
	case <-ctx.Done():
		ch <- prometheus.MustNewConstMetric(c.success, prometheus.GaugeValue, 0)

		return
	}

	if ctx.Err() != nil || c.source == nil {
		ch <- prometheus.MustNewConstMetric(c.success, prometheus.GaugeValue, 0)

		return
	}

	sample, err := c.source.ObservationSample(ctx)
	if err != nil || ctx.Err() != nil {
		ch <- prometheus.MustNewConstMetric(c.success, prometheus.GaugeValue, 0)

		return
	}
	// Build the complete sample before emission so expiry cannot leave half a sample.
	metrics := []prometheus.Metric{
		prometheus.MustNewConstMetric(c.success, prometheus.GaugeValue, 1),
		prometheus.MustNewConstMetric(c.available, prometheus.GaugeValue, boolGauge(sample.InventoryAvailable)),
		prometheus.MustNewConstMetric(c.sampleTime, prometheus.GaugeValue, float64(time.Now().Unix())),
	}
	for _, population := range []struct {
		state string
		count int
	}{
		{state: "monitored", count: sample.Monitored},
		{state: "observed", count: sample.Observed},
		{state: "missing", count: sample.Missing},
		{state: "partial", count: sample.Partial},
	} {
		metrics = append(metrics, prometheus.MustNewConstMetric(c.repositories, prometheus.GaugeValue, float64(population.count), population.state))
	}

	for _, timestamp := range []struct {
		desc  *prometheus.Desc
		value time.Time
	}{
		{desc: c.inventoryTime, value: sample.InventoryCollectedAt},
		{desc: c.oldestTime, value: sample.OldestCollectedAt},
		{desc: c.newestTime, value: sample.NewestCollectedAt},
	} {
		if !timestamp.value.IsZero() {
			metrics = append(metrics, prometheus.MustNewConstMetric(timestamp.desc, prometheus.GaugeValue, float64(timestamp.value.Unix())+float64(timestamp.value.Nanosecond())/float64(time.Second)))
		}
	}

	if ctx.Err() != nil {
		ch <- prometheus.MustNewConstMetric(c.success, prometheus.GaugeValue, 0)

		return
	}

	for _, metric := range metrics {
		ch <- metric
	}
}

func boolGauge(value bool) float64 {
	if value {
		return 1
	}

	return 0
}

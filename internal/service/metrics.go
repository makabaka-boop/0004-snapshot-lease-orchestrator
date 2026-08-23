package service

// Metrics is the observability surface consumed by the service. It is
// intentionally minimal to avoid coupling the service to any concrete
// metrics implementation; the HTTP layer exposes a concrete implementation.
type Metrics interface {
	// Inc increments the named counter by one.
	Inc(name string)
	// SetGauge sets an absolute gauge value.
	SetGauge(name string, value int64)
}

// noopMetrics discards all observations when no collector is configured.
type noopMetrics struct{}

func (noopMetrics) Inc(string)             {}
func (noopMetrics) SetGauge(string, int64) {}

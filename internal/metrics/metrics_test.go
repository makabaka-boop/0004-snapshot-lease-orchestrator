package metrics

import (
	"strings"
	"testing"
)

func TestRegistryWrite(t *testing.T) {
	r := NewRegistry()
	r.Inc("leases_acquired")
	r.Inc("leases_acquired")
	r.SetGauge("active_leases", 5)

	var sb strings.Builder
	if err := r.Write(&sb); err != nil {
		t.Fatalf("write: %v", err)
	}
	out := sb.String()
	if !strings.Contains(out, "leases_acquired 2") {
		t.Fatalf("expected counter value, got:\n%s", out)
	}
	if !strings.Contains(out, "active_leases 5") {
		t.Fatalf("expected gauge value, got:\n%s", out)
	}
}

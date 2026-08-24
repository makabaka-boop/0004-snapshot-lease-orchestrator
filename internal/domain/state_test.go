package domain

import (
	"testing"
	"time"
)

func TestLeaseExpired(t *testing.T) {
	now := mustTime("2024-01-01T00:00:00Z")
	before := mustTime("2024-01-01T00:00:01Z")
	after := mustTime("2023-12-31T23:59:59Z")
	if !LeaseExpired(after, now) {
		t.Fatalf("expected expired")
	}
	if LeaseExpired(before, now) {
		t.Fatalf("expected not expired")
	}
}

func mustTime(s string) (t time.Time) { t, _ = time.Parse(time.RFC3339, s); return }

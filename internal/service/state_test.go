package service

import (
	"testing"

	"snapshot-lease/internal/domain"
)

func TestStateTransitions(t *testing.T) {
	if err := domain.NextSnapshotStatus("creating", "ready"); err != nil {
		t.Fatalf("creating->ready should be valid: %v", err)
	}
	if err := domain.NextSnapshotStatus("ready", "releasing"); err != nil {
		t.Fatalf("ready->releasing should be valid: %v", err)
	}
	if err := domain.NextSnapshotStatus("releasing", "failed"); err != nil {
		t.Fatalf("releasing->failed should be valid: %v", err)
	}
	if err := domain.NextSnapshotStatus("released", "releasing"); err == nil {
		t.Fatalf("released->releasing should be invalid")
	}
	if err := domain.NextSnapshotStatus("ready", "ready"); err == nil {
		t.Fatalf("ready->ready should be invalid")
	}
}

func TestValidateHelpers(t *testing.T) {
	if !domain.ValidateResourceType("readonly_snapshot") {
		t.Fatalf("readonly_snapshot should be valid")
	}
	if !domain.ValidateEngine("postgres") || !domain.ValidateEngine("mysql") {
		t.Fatalf("postgres/mysql should be valid engines")
	}
	if domain.ValidateEngine("oracle") {
		t.Fatalf("oracle should be invalid")
	}
}

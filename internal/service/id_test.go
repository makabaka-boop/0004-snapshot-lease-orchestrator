package service

import (
	"testing"
)

func TestNewID(t *testing.T) {
	a := newID()
	b := newID()
	if a == b {
		t.Fatalf("expected distinct ids, got %s", a)
	}
	if len(a) != 32 {
		t.Fatalf("expected 32-char hex id, got %d", len(a))
	}
}

package logging

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestStructuredLoggerEmitsJSON(t *testing.T) {
	var buf bytes.Buffer
	l := NewStructuredLogger(&buf).With("component", "reclaimer")
	l.Info("hello")
	l.Error("boom", nil)

	lines := bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n"))
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(lines))
	}
	for _, line := range lines {
		var m map[string]interface{}
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatalf("line not valid JSON: %s (%v)", line, err)
		}
		if m["component"] != "reclaimer" {
			t.Fatalf("expected component field, got %v", m)
		}
		if m["ts"] == "" {
			t.Fatalf("expected ts field")
		}
	}
}

package logging

import (
	"encoding/json"
	"io"
	"log"
	"time"
)

// StructuredLogger emits JSON log lines to the given writer, providing machine
// parseable operational logs for the service and reclaimer.
type StructuredLogger struct {
	out    io.Writer
	fields map[string]interface{}
}

// NewStructuredLogger returns a logger writing JSON lines to out.
func NewStructuredLogger(out io.Writer) *StructuredLogger {
	return &StructuredLogger{out: out, fields: map[string]interface{}{}}
}

// With returns a child logger carrying an additional key/value pair.
func (l *StructuredLogger) With(key string, value interface{}) *StructuredLogger {
	cp := make(map[string]interface{}, len(l.fields)+1)
	for k, v := range l.fields {
		cp[k] = v
	}
	cp[key] = value
	return &StructuredLogger{out: l.out, fields: cp}
}

// Info logs an informational message.
func (l *StructuredLogger) Info(msg string) { l.emit("info", msg, nil) }

// Error logs an error message.
func (l *StructuredLogger) Error(msg string, err error) { l.emit("error", msg, err) }

// Warn logs a warning message.
func (l *StructuredLogger) Warn(msg string) { l.emit("warn", msg, nil) }

func (l *StructuredLogger) emit(level, msg string, err error) {
	entry := map[string]interface{}{
		"ts":    time.Now().UTC().Format(time.RFC3339Nano),
		"level": level,
		"msg":   msg,
	}
	for k, v := range l.fields {
		entry[k] = v
	}
	if err != nil {
		entry["error"] = err.Error()
	}
	b, _ := json.Marshal(entry)
	l.write(string(b))
}

// Stdlib returns an adapter satisfying *log.Logger for components that accept
// the standard logger type (e.g. the reclaimer).
func (l *StructuredLogger) Stdlib() *log.Logger {
	return log.New(l.out, "", 0)
}

func (l *StructuredLogger) write(line string) {
	_, _ = l.out.Write([]byte(line + "\n"))
}

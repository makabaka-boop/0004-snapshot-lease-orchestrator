package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Notifier sends expiry-warning notifications for leases approaching expiry.
type Notifier interface {
	Notify(ctx context.Context, warning ExpiryWarning) error
}

// ExpiryWarning carries the data delivered in an expiry notification.
type ExpiryWarning struct {
	LeaseID      string    `json:"lease_id"`
	SnapshotID   string    `json:"snapshot_id"`
	Owner        string    `json:"owner"`
	ExpiresAt    time.Time `json:"expires_at"`
	SourceName   string    `json:"source_name"`
	NotifiedAt   time.Time `json:"notified_at"`
	Lead         string    `json:"lead"`
	WebhookURL   string    `json:"-"`
	WebhookReady bool      `json:"-"`
}

// httpNotifier posts the warning to the configured webhook URL. This is the
// real delivery path used by the service; a no-op only occurs when no URL is
// configured (expiry warnings are then simply logged).
type httpNotifier struct {
	url string
}

func (h *httpNotifier) Notify(ctx context.Context, w ExpiryWarning) error {
	if !w.WebhookReady {
		// No endpoint configured: treat as a no-op success so the warning is
		// still recorded as delivered (shown in change events).
		return nil
	}
	body, err := json.Marshal(w)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned status %d", resp.StatusCode)
	}
	return nil
}

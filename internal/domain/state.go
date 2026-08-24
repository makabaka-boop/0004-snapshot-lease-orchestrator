package domain

import "time"

// ValidateResourceType reports whether t is a supported resource type.
func ValidateResourceType(t string) bool {
	return t == ResourceTypeReadonlySnapshot
}

// ValidateEngine reports whether e is a supported engine.
func ValidateEngine(e string) bool {
	return e == EnginePostgres || e == EngineMySQL
}

// NextSnapshotStatus returns the valid target status for a given transition
// attempt, or an error if the transition is not permitted.
func NextSnapshotStatus(from, to string) error {
	allowed := map[string]map[string]bool{
		SnapshotStatusCreating: {
			SnapshotStatusReady:  true,
			SnapshotStatusFailed: true,
		},
		SnapshotStatusReady: {
			SnapshotStatusReleasing: true,
		},
		SnapshotStatusReleasing: {
			SnapshotStatusReleased: true,
			SnapshotStatusFailed:   true,
		},
	}
	if targets, ok := allowed[from]; ok && targets[to] {
		return nil
	}
	return ErrStateTransition
}

// IsSnapshotTerminal reports whether s is a terminal snapshot state.
func IsSnapshotTerminal(s string) bool {
	return s == SnapshotStatusReleased || s == SnapshotStatusFailed
}

// IsLeaseTerminal reports whether s is a terminal lease state.
func IsLeaseTerminal(s string) bool {
	return s == LeaseStatusReleased || s == LeaseStatusExpired
}

// LeaseExpired reports whether the lease has passed its expiry.
func LeaseExpired(expiresAt time.Time, now time.Time) bool {
	return !now.Before(expiresAt)
}

// LeaseWithinWarningWindow reports whether the lease will expire within the
// configured warning lead time, used to drive expiry notifications.
func LeaseWithinWarningWindow(expiresAt time.Time, lead time.Duration, now time.Time) bool {
	if lead <= 0 {
		return false
	}
	d := time.Until(expiresAt)
	return d >= 0 && d <= lead
}

// EffectiveExpiry applies the grace period to the nominal expiry, yielding the
// moment after which the reclaimer may actually expire a lease.
func EffectiveExpiry(expiresAt time.Time, grace time.Duration) time.Time {
	return expiresAt.Add(grace)
}

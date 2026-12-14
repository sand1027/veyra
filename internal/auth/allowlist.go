package auth

// IP allowlisting: a per-database list of CIDR ranges permitted to
// reach the administrative HTTP API, per docs/FRONTEND_DESIGN.md
// §3.9's "IP allowlisting: CIDR list editor with validation; a 'will
// this lock me out' warning if the current user's detected IP isn't
// covered." The self-lockout check itself lives in the HTTP handler
// (internal/server/admin_http_security.go), which is the only layer
// that knows the current caller's address; this package only stores
// and validates the list and answers "is this IP in it."
//
// Stored as a single JSON blob (not a scanned list like users/API
// keys) since the whole list is always read and replaced together —
// there is no per-entry lookup/update, only "get the list" and
// "replace the list."

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"time"

	"veyra/internal/engine/storage"
)

const allowlistKey = "$security_allowlist"

// AllowlistEntry is one CIDR range permitted through the allowlist.
type AllowlistEntry struct {
	CIDR      string    `json:"cidr"`
	Label     string    `json:"label"`
	CreatedAt time.Time `json:"createdAt"`
}

// GetAllowlist returns db's currently configured allowlist, or a nil
// slice if none has ever been saved.
func GetAllowlist(ctx context.Context, store *storage.Storage) ([]AllowlistEntry, error) {
	raw, found, err := store.Get(ctx, []byte(allowlistKey))
	if err != nil || !found {
		return nil, err
	}
	var entries []AllowlistEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("auth: decoding allowlist: %w", err)
	}
	return entries, nil
}

// ValidateCIDR reports whether cidr parses as a valid IPv4 or IPv6
// CIDR range (e.g. "10.0.0.0/8", "203.0.113.5/32", "::1/128").
func ValidateCIDR(cidr string) error {
	if _, _, err := net.ParseCIDR(cidr); err != nil {
		return fmt.Errorf("auth: invalid CIDR %q: %w", cidr, err)
	}
	return nil
}

// SetAllowlist replaces store's entire allowlist with entries. Callers
// are expected to have already validated each entry's CIDR (e.g. via
// ValidateCIDR) and to have done any "would this lock the current
// caller out" check themselves — this function has no notion of who
// is calling it from where.
func SetAllowlist(ctx context.Context, store *storage.Storage, entries []AllowlistEntry) error {
	encoded, err := json.Marshal(entries)
	if err != nil {
		return fmt.Errorf("auth: encoding allowlist: %w", err)
	}
	return store.Put(ctx, []byte(allowlistKey), encoded)
}

// IsAllowed reports whether remoteIP (a bare IP address, no port) is
// permitted by entries.
//
// An empty/nil entries list means no allowlist has ever been
// configured, which IsAllowed treats as "every address is allowed" —
// allowlisting is opt-in. Only a deliberately saved non-empty list
// that excludes an address actually blocks it; configuring zero
// entries (the default, un-configured state) must never silently
// lock out every client.
func IsAllowed(entries []AllowlistEntry, remoteIP string) bool {
	if len(entries) == 0 {
		return true
	}
	ip := net.ParseIP(remoteIP)
	if ip == nil {
		return false
	}
	for _, e := range entries {
		_, network, err := net.ParseCIDR(e.CIDR)
		if err != nil {
			continue // already validated at save time; skip defensively rather than panic
		}
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

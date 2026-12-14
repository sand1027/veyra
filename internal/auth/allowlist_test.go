package auth

import (
	"context"
	"testing"
)

func TestIsAllowed_EmptyListAllowsEverything(t *testing.T) {
	if !IsAllowed(nil, "203.0.113.5") {
		t.Error("IsAllowed(nil, ...) = false, want true (unconfigured allowlist allows everyone)")
	}
	if !IsAllowed([]AllowlistEntry{}, "203.0.113.5") {
		t.Error("IsAllowed([]AllowlistEntry{}, ...) = false, want true")
	}
}

func TestIsAllowed_MatchesCoveredAddress(t *testing.T) {
	entries := []AllowlistEntry{{CIDR: "10.0.0.0/8", Label: "office"}}
	if !IsAllowed(entries, "10.1.2.3") {
		t.Error("IsAllowed() = false, want true for an address inside 10.0.0.0/8")
	}
}

func TestIsAllowed_RejectsUncoveredAddress(t *testing.T) {
	entries := []AllowlistEntry{{CIDR: "10.0.0.0/8", Label: "office"}}
	if IsAllowed(entries, "203.0.113.5") {
		t.Error("IsAllowed() = true, want false for an address outside every entry")
	}
}

func TestIsAllowed_MatchesExactSingleAddress(t *testing.T) {
	entries := []AllowlistEntry{{CIDR: "203.0.113.5/32", Label: "home"}}
	if !IsAllowed(entries, "203.0.113.5") {
		t.Error("IsAllowed() = false, want true for an exact /32 match")
	}
	if IsAllowed(entries, "203.0.113.6") {
		t.Error("IsAllowed() = true, want false for a different address")
	}
}

func TestIsAllowed_SupportsIPv6(t *testing.T) {
	entries := []AllowlistEntry{{CIDR: "::1/128", Label: "localhost"}}
	if !IsAllowed(entries, "::1") {
		t.Error("IsAllowed() = false, want true for ::1 against ::1/128")
	}
}

func TestIsAllowed_RejectsUnparseableAddress(t *testing.T) {
	entries := []AllowlistEntry{{CIDR: "10.0.0.0/8", Label: "office"}}
	if IsAllowed(entries, "not-an-ip") {
		t.Error("IsAllowed() = true, want false for an unparseable address")
	}
}

func TestValidateCIDR(t *testing.T) {
	if err := ValidateCIDR("10.0.0.0/8"); err != nil {
		t.Errorf("ValidateCIDR(valid) error = %v, want nil", err)
	}
	if err := ValidateCIDR("not-a-cidr"); err == nil {
		t.Error("ValidateCIDR(invalid) error = nil, want an error")
	}
}

func TestGetAllowlist_And_SetAllowlist_RoundTrip(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)

	empty, err := GetAllowlist(ctx, store)
	if err != nil {
		t.Fatalf("GetAllowlist() error: %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("GetAllowlist() before any Set = %+v, want empty", empty)
	}

	entries := []AllowlistEntry{{CIDR: "10.0.0.0/8", Label: "office"}, {CIDR: "192.168.1.1/32", Label: "home"}}
	if err := SetAllowlist(ctx, store, entries); err != nil {
		t.Fatalf("SetAllowlist() error: %v", err)
	}

	got, err := GetAllowlist(ctx, store)
	if err != nil {
		t.Fatalf("GetAllowlist() error: %v", err)
	}
	if len(got) != 2 || got[0].CIDR != "10.0.0.0/8" || got[1].CIDR != "192.168.1.1/32" {
		t.Errorf("GetAllowlist() = %+v, want the two saved entries in order", got)
	}
}

func TestSetAllowlist_EmptyClearsIt(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	SetAllowlist(ctx, store, []AllowlistEntry{{CIDR: "10.0.0.0/8", Label: "office"}})

	if err := SetAllowlist(ctx, store, nil); err != nil {
		t.Fatalf("SetAllowlist(nil) error: %v", err)
	}
	got, err := GetAllowlist(ctx, store)
	if err != nil {
		t.Fatalf("GetAllowlist() error: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("GetAllowlist() after clearing = %+v, want empty", got)
	}
}

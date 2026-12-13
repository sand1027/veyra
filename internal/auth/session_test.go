package auth

import (
	"testing"
	"time"
)

func TestSessionManager_IssueAndValidate(t *testing.T) {
	m := NewSessionManager(time.Hour)
	token, err := m.Issue("alice", "ReadWrite", "app")
	if err != nil {
		t.Fatalf("Issue() error: %v", err)
	}

	s, err := m.Validate(token)
	if err != nil {
		t.Fatalf("Validate() error: %v", err)
	}
	if s.Username != "alice" || s.Role != "ReadWrite" || s.Database != "app" {
		t.Errorf("Validate() = %+v, want alice/ReadWrite/app", s)
	}
}

func TestSessionManager_RejectsUnknownToken(t *testing.T) {
	m := NewSessionManager(time.Hour)
	if _, err := m.Validate("bogus-token"); err == nil {
		t.Fatal("Validate() succeeded on an unknown token, want error")
	}
}

func TestSessionManager_ExpiresSessions(t *testing.T) {
	m := NewSessionManager(10 * time.Millisecond)
	token, _ := m.Issue("alice", "ReadWrite", "app")

	time.Sleep(30 * time.Millisecond)
	if _, err := m.Validate(token); err == nil {
		t.Fatal("Validate() succeeded on an expired token, want error")
	}
}

func TestSessionManager_Revoke(t *testing.T) {
	m := NewSessionManager(time.Hour)
	token, _ := m.Issue("alice", "ReadWrite", "app")
	m.Revoke(token)

	if _, err := m.Validate(token); err == nil {
		t.Fatal("Validate() succeeded on a revoked token, want error")
	}
}

func TestSessionManager_TokensAreUnique(t *testing.T) {
	m := NewSessionManager(time.Hour)
	seen := make(map[string]bool)
	for i := 0; i < 1000; i++ {
		token, err := m.Issue("user", "role", "app")
		if err != nil {
			t.Fatalf("Issue() error: %v", err)
		}
		if seen[token] {
			t.Fatalf("duplicate token generated: %s", token)
		}
		seen[token] = true
	}
}

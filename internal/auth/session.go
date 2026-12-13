package auth

import (
	"fmt"
	"sync"
	"time"
)

// Session is an authenticated connection's identity, per
// docs/API_AND_SDK_SPEC.md §3: issued once at Authenticate time, used
// for every subsequent request on that connection, never re-sent as
// credentials. Database is the single database this session was
// authenticated against — credentials are per-database
// (docs/DEPLOYMENT_AND_SECURITY.md §6), so a session is scoped to
// exactly one; accessing a different database requires a fresh
// Authenticate call (the Go SDK does this automatically — see
// sdk/go's Database method).
type Session struct {
	Username  string
	Role      string
	Database  string
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// SessionManager issues and validates session tokens. Sessions are
// in-memory only (not persisted across a server restart) — consistent
// with "not reusable on a different connection" in
// docs/API_AND_SDK_SPEC.md §3: a session is tied to this process's
// lifetime and a specific authenticated connection, not a durable
// credential itself.
type SessionManager struct {
	mu       sync.Mutex
	sessions map[string]Session
	ttl      time.Duration
}

// DefaultSessionTTL bounds how long a session token remains valid
// without the client re-authenticating.
const DefaultSessionTTL = 24 * time.Hour

// NewSessionManager creates a SessionManager. ttl <= 0 uses
// DefaultSessionTTL.
func NewSessionManager(ttl time.Duration) *SessionManager {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	return &SessionManager{sessions: make(map[string]Session), ttl: ttl}
}

// Issue creates a new session for username/role scoped to database,
// returning its token.
func (m *SessionManager) Issue(username, role, database string) (string, error) {
	token, err := RandomToken()
	if err != nil {
		return "", err
	}
	now := time.Now()
	m.mu.Lock()
	m.sessions[token] = Session{Username: username, Role: role, Database: database, IssuedAt: now, ExpiresAt: now.Add(m.ttl)}
	m.mu.Unlock()
	return token, nil
}

// Validate returns the session for token if it exists and has not
// expired.
func (m *SessionManager) Validate(token string) (Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[token]
	if !ok {
		return Session{}, fmt.Errorf("auth: invalid session token")
	}
	if time.Now().After(s.ExpiresAt) {
		delete(m.sessions, token)
		return Session{}, fmt.Errorf("auth: session token expired")
	}
	return s, nil
}

// Revoke invalidates a session immediately (e.g. on explicit logout).
func (m *SessionManager) Revoke(token string) {
	m.mu.Lock()
	delete(m.sessions, token)
	m.mu.Unlock()
}

// Count returns the number of currently tracked sessions (including
// possibly-expired ones not yet garbage-collected by a Validate call)
// — for tests and future connection-count metrics.
func (m *SessionManager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

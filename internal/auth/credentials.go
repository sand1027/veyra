// Package auth implements credential storage and session verification
// for Veyra's data-plane server, per
// docs/DEPLOYMENT_AND_SECURITY.md §6: per-database username/password
// credentials, hashed with argon2id, stored in the same
// engine/storage.Storage as the database's own data (its own
// reserved keyspace) — not in any external system — so a self-hosted
// database has no control-plane dependency for authentication, per
// that document's explicit design goal.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"

	"veyra/internal/engine/storage"

	"golang.org/x/crypto/argon2"
)

var (
	ErrUserAlreadyExists  = errors.New("auth: user already exists")
	ErrUserNotFound       = errors.New("auth: user not found")
	ErrInvalidCredentials = errors.New("auth: invalid username or password")
)

const (
	credentialNamespace = "$auth_users"
	saltSize            = 16
)

// argon2Params are conservative, documented defaults appropriate for
// interactive login (not a high-throughput path) —
// time=1, memory=64MiB, threads=4, per the Go argon2id package's own
// recommended baseline.
var argon2Params = struct {
	time, memory uint32
	threads      uint8
	keyLen       uint32
}{time: 1, memory: 64 * 1024, threads: 4, keyLen: 32}

type storedCredential struct {
	Salt []byte `json:"salt"`
	Hash []byte `json:"hash"`
	Role string `json:"role"`
}

func credentialKeyPrefix() []byte {
	prefix := binary.AppendUvarint(nil, uint64(len(credentialNamespace)))
	return append(prefix, credentialNamespace...)
}

func credentialKey(username string) []byte {
	return append(credentialKeyPrefix(), username...)
}

// UserInfo describes one registered user, for ListUsers — just enough
// to render a Users table (admin_http_users.go's dashboard-facing
// handler); it deliberately excludes the password hash/salt, which
// never leaves this package.
type UserInfo struct {
	Username string
	Role     string
}

// ListUsers returns every user registered against store, ordered by
// username (the storage engine's Scanner already yields keys in
// ascending order, so no separate sort is needed). It scans the whole
// keyspace and filters by the credential namespace's key prefix, the
// same approach collection/index listing uses elsewhere in the
// engine — this package has no secondary index of its own to avoid
// building one for a lookup that is never on a hot path (login is
// a point Get, not a scan).
func ListUsers(ctx context.Context, store *storage.Storage) ([]UserInfo, error) {
	scanner, err := store.NewScanner(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth: listing users: %w", err)
	}
	prefix := credentialKeyPrefix()
	var users []UserInfo
	for scanner.Next() {
		entry := scanner.Entry()
		if len(entry.Key) < len(prefix) || string(entry.Key[:len(prefix)]) != string(prefix) {
			continue
		}
		var cred storedCredential
		if err := json.Unmarshal(entry.Value, &cred); err != nil {
			return nil, fmt.Errorf("auth: decoding stored credential: %w", err)
		}
		users = append(users, UserInfo{Username: string(entry.Key[len(prefix):]), Role: cred.Role})
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("auth: listing users: %w", err)
	}
	return users, nil
}

func hashPassword(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, argon2Params.time, argon2Params.memory, argon2Params.threads, argon2Params.keyLen)
}

// CreateUser creates a new credential. Returns ErrUserAlreadyExists if
// username is already registered.
func CreateUser(ctx context.Context, store *storage.Storage, username, password, role string) error {
	if username == "" || password == "" {
		return fmt.Errorf("auth: username and password must not be empty")
	}
	if _, found, err := store.Get(ctx, credentialKey(username)); err != nil {
		return err
	} else if found {
		return fmt.Errorf("%w: %q", ErrUserAlreadyExists, username)
	}

	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return fmt.Errorf("auth: generating salt: %w", err)
	}
	cred := storedCredential{Salt: salt, Hash: hashPassword(password, salt), Role: role}
	encoded, err := json.Marshal(cred)
	if err != nil {
		return fmt.Errorf("auth: encoding credential: %w", err)
	}
	return store.Put(ctx, credentialKey(username), encoded)
}

// VerifyPassword checks username/password against the stored
// credential, returning the user's role on success. Uses a
// constant-time comparison for the hash check to avoid a timing side
// channel, and reports exactly one of ErrUserNotFound or
// ErrInvalidCredentials — but see the doc comment on
// why callers should not surface that distinction to an unauthenticated
// client (to avoid username enumeration), only log it server-side.
func VerifyPassword(ctx context.Context, store *storage.Storage, username, password string) (role string, err error) {
	raw, found, err := store.Get(ctx, credentialKey(username))
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("%w: %q", ErrUserNotFound, username)
	}
	var cred storedCredential
	if err := json.Unmarshal(raw, &cred); err != nil {
		return "", fmt.Errorf("auth: decoding stored credential: %w", err)
	}
	computed := hashPassword(password, cred.Salt)
	if subtle.ConstantTimeCompare(computed, cred.Hash) != 1 {
		return "", ErrInvalidCredentials
	}
	return cred.Role, nil
}

// DeleteUser removes username's credential.
func DeleteUser(ctx context.Context, store *storage.Storage, username string) error {
	if _, found, err := store.Get(ctx, credentialKey(username)); err != nil {
		return err
	} else if !found {
		return fmt.Errorf("%w: %q", ErrUserNotFound, username)
	}
	return store.Delete(ctx, credentialKey(username))
}

// RotatePassword replaces username's password, keeping its role.
func RotatePassword(ctx context.Context, store *storage.Storage, username, newPassword string) error {
	raw, found, err := store.Get(ctx, credentialKey(username))
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: %q", ErrUserNotFound, username)
	}
	var cred storedCredential
	if err := json.Unmarshal(raw, &cred); err != nil {
		return fmt.Errorf("auth: decoding stored credential: %w", err)
	}
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return fmt.Errorf("auth: generating salt: %w", err)
	}
	cred.Salt = salt
	cred.Hash = hashPassword(newPassword, salt)
	encoded, err := json.Marshal(cred)
	if err != nil {
		return fmt.Errorf("auth: encoding credential: %w", err)
	}
	return store.Put(ctx, credentialKey(username), encoded)
}

// RandomToken generates a high-entropy, URL-safe token — used for
// session tokens (session.go) and, in later milestones, API keys.
func RandomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("auth: generating random token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

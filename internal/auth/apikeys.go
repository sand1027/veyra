package auth

// API keys: a per-database bearer credential, stored the same way as
// a user credential (its own reserved keyspace in the same
// engine/storage.Storage, no external system), but meant for
// programmatic/local access (scripts, the dashboard's own Security
// page, a future CLI) rather than an interactive login — the
// self-hosted instance's answer to "give me a long-lived token
// instead of a username/password," per docs/FRONTEND_DESIGN.md §3.9's
// "Credentials: reveal-once/regenerate" UI.
//
// Today an API key authenticates only against the administrative HTTP
// API (internal/server/admin_http.go's requireAdminForPathDatabase) —
// the same surface the dashboard itself uses — not yet the gRPC
// data-plane Authenticate path an SDK client uses; extending it there
// is tracked as follow-up, not pretended to already work.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"veyra/internal/engine/storage"
)

var (
	ErrAPIKeyNotFound = errors.New("auth: api key not found")
	ErrInvalidAPIKey  = errors.New("auth: invalid api key")
)

const (
	apiKeyNamespace      = "$auth_apikeys"
	apiKeyTokenSeparator = "."
	apiKeyIDSize         = 12
	apiKeySecretSize     = 32
)

func apiKeyKeyPrefix() []byte {
	prefix := binary.AppendUvarint(nil, uint64(len(apiKeyNamespace)))
	return append(prefix, apiKeyNamespace...)
}

func apiKeyStorageKey(id string) []byte {
	return append(apiKeyKeyPrefix(), id...)
}

type storedAPIKey struct {
	SecretHash []byte `json:"secretHash"`
	Role       string `json:"role"`
	Label      string `json:"label"`
	CreatedAt  int64  `json:"createdAtMillis"`
}

// APIKeyInfo describes one API key's metadata — never its secret,
// which is never stored anywhere after creation (only its hash is).
type APIKeyInfo struct {
	ID        string
	Label     string
	Role      string
	CreatedAt time.Time
}

// hashAPIKeySecret hashes an API key's secret half with plain
// SHA-256, not auth.argon2Params the way CreateUser hashes a human
// password: argon2id's deliberate slowness defends against brute-
// forcing a *low-entropy, human-chosen* password; an API key's secret
// is 256 bits of crypto/rand output, already far beyond brute-force
// range, so a fast hash with a constant-time compare is the right
// tool here — the same choice GitHub's and Stripe's token schemes
// make, reserving slow password hashing for actual passwords.
func hashAPIKeySecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// CreateAPIKey generates a new API key for role, labeled label
// (a human-readable name shown in the Security page's list, since the
// key's own ID is an opaque random string), and returns its ID and
// one-time-revealed token ("<id>.<secret>"). Only the ID and the
// secret's hash are ever stored; losing the token means the key must
// be revoked and a new one created, exactly like the dashboard's
// "reveal-once" UI states.
func CreateAPIKey(ctx context.Context, store *storage.Storage, label, role string) (id string, token string, err error) {
	idBytes := make([]byte, apiKeyIDSize)
	if _, err := rand.Read(idBytes); err != nil {
		return "", "", fmt.Errorf("auth: generating api key id: %w", err)
	}
	id = base64.RawURLEncoding.EncodeToString(idBytes)

	secretBytes := make([]byte, apiKeySecretSize)
	if _, err := rand.Read(secretBytes); err != nil {
		return "", "", fmt.Errorf("auth: generating api key secret: %w", err)
	}
	secret := base64.RawURLEncoding.EncodeToString(secretBytes)

	stored := storedAPIKey{SecretHash: hashAPIKeySecret(secret), Role: role, Label: label, CreatedAt: time.Now().UnixMilli()}
	encoded, err := json.Marshal(stored)
	if err != nil {
		return "", "", fmt.Errorf("auth: encoding api key: %w", err)
	}
	if err := store.Put(ctx, apiKeyStorageKey(id), encoded); err != nil {
		return "", "", err
	}
	return id, id + apiKeyTokenSeparator + secret, nil
}

// VerifyAPIKey checks token (the full "<id>.<secret>" string handed
// out once by CreateAPIKey) against store, returning the key's role
// on success.
func VerifyAPIKey(ctx context.Context, store *storage.Storage, token string) (role string, err error) {
	id, secret, ok := strings.Cut(token, apiKeyTokenSeparator)
	if !ok || id == "" || secret == "" {
		return "", ErrInvalidAPIKey
	}
	raw, found, err := store.Get(ctx, apiKeyStorageKey(id))
	if err != nil {
		return "", err
	}
	if !found {
		return "", ErrInvalidAPIKey
	}
	var stored storedAPIKey
	if err := json.Unmarshal(raw, &stored); err != nil {
		return "", fmt.Errorf("auth: decoding api key: %w", err)
	}
	computed := hashAPIKeySecret(secret)
	if subtle.ConstantTimeCompare(computed, stored.SecretHash) != 1 {
		return "", ErrInvalidAPIKey
	}
	return stored.Role, nil
}

// ListAPIKeys returns every API key's metadata (never a secret or its
// hash), scanning the keyspace and filtering by prefix the same way
// ListUsers does — same reasoning: key listing is never a hot path,
// so no secondary index was worth building for it.
func ListAPIKeys(ctx context.Context, store *storage.Storage) ([]APIKeyInfo, error) {
	scanner, err := store.NewScanner(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth: listing api keys: %w", err)
	}
	prefix := apiKeyKeyPrefix()
	var keys []APIKeyInfo
	for scanner.Next() {
		entry := scanner.Entry()
		if len(entry.Key) < len(prefix) || string(entry.Key[:len(prefix)]) != string(prefix) {
			continue
		}
		var stored storedAPIKey
		if err := json.Unmarshal(entry.Value, &stored); err != nil {
			return nil, fmt.Errorf("auth: decoding api key: %w", err)
		}
		keys = append(keys, APIKeyInfo{
			ID:        string(entry.Key[len(prefix):]),
			Label:     stored.Label,
			Role:      stored.Role,
			CreatedAt: time.UnixMilli(stored.CreatedAt),
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("auth: listing api keys: %w", err)
	}
	return keys, nil
}

// RevokeAPIKey deletes the API key identified by id.
func RevokeAPIKey(ctx context.Context, store *storage.Storage, id string) error {
	if _, found, err := store.Get(ctx, apiKeyStorageKey(id)); err != nil {
		return err
	} else if !found {
		return fmt.Errorf("%w: %q", ErrAPIKeyNotFound, id)
	}
	return store.Delete(ctx, apiKeyStorageKey(id))
}

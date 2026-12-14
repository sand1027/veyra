package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestCreateAPIKey_And_VerifyAPIKey(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)

	id, token, err := CreateAPIKey(ctx, store, "ci-script", RoleReadWrite)
	if err != nil {
		t.Fatalf("CreateAPIKey() error: %v", err)
	}
	if id == "" || token == "" {
		t.Fatalf("CreateAPIKey() returned empty id/token: id=%q token=%q", id, token)
	}
	if !strings.HasPrefix(token, id+apiKeyTokenSeparator) {
		t.Errorf("token = %q, want it to start with id %q followed by %q", token, id, apiKeyTokenSeparator)
	}

	role, err := VerifyAPIKey(ctx, store, token)
	if err != nil {
		t.Fatalf("VerifyAPIKey() error: %v", err)
	}
	if role != RoleReadWrite {
		t.Errorf("role = %q, want ReadWrite", role)
	}
}

func TestVerifyAPIKey_RejectsTamperedSecret(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	id, token, _ := CreateAPIKey(ctx, store, "ci-script", RoleReadWrite)

	tampered := id + apiKeyTokenSeparator + "not-the-real-secret"
	if _, err := VerifyAPIKey(ctx, store, tampered); !errors.Is(err, ErrInvalidAPIKey) {
		t.Fatalf("VerifyAPIKey(tampered) error = %v, want ErrInvalidAPIKey", err)
	}
	_ = token
}

func TestVerifyAPIKey_RejectsUnknownID(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)

	if _, err := VerifyAPIKey(ctx, store, "nonexistent-id.some-secret"); !errors.Is(err, ErrInvalidAPIKey) {
		t.Fatalf("VerifyAPIKey() error = %v, want ErrInvalidAPIKey", err)
	}
}

func TestVerifyAPIKey_RejectsMalformedToken(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)

	if _, err := VerifyAPIKey(ctx, store, "no-separator-at-all"); !errors.Is(err, ErrInvalidAPIKey) {
		t.Fatalf("VerifyAPIKey(malformed) error = %v, want ErrInvalidAPIKey", err)
	}
}

func TestListAPIKeys_ReturnsMetadataNotSecrets(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	id1, token1, _ := CreateAPIKey(ctx, store, "ci-script", RoleReadWrite)
	id2, _, _ := CreateAPIKey(ctx, store, "backup-job", RoleReadOnly)

	keys, err := ListAPIKeys(ctx, store)
	if err != nil {
		t.Fatalf("ListAPIKeys() error: %v", err)
	}
	if len(keys) != 2 {
		t.Fatalf("len(keys) = %d, want 2 (got %+v)", len(keys), keys)
	}
	byID := map[string]APIKeyInfo{}
	for _, k := range keys {
		byID[k.ID] = k
	}
	if byID[id1].Label != "ci-script" || byID[id1].Role != RoleReadWrite {
		t.Errorf("key 1 = %+v, want label=ci-script role=ReadWrite", byID[id1])
	}
	if byID[id2].Label != "backup-job" || byID[id2].Role != RoleReadOnly {
		t.Errorf("key 2 = %+v, want label=backup-job role=ReadOnly", byID[id2])
	}
	_, secret, _ := strings.Cut(token1, apiKeyTokenSeparator)
	for _, k := range keys {
		if k.ID == secret || k.Label == secret {
			t.Fatal("ListAPIKeys() leaked the secret")
		}
	}
}

func TestRevokeAPIKey(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	id, token, _ := CreateAPIKey(ctx, store, "ci-script", RoleReadWrite)

	if err := RevokeAPIKey(ctx, store, id); err != nil {
		t.Fatalf("RevokeAPIKey() error: %v", err)
	}
	if _, err := VerifyAPIKey(ctx, store, token); !errors.Is(err, ErrInvalidAPIKey) {
		t.Errorf("VerifyAPIKey() after revoke error = %v, want ErrInvalidAPIKey", err)
	}
}

func TestRevokeAPIKey_UnknownIDReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)

	if err := RevokeAPIKey(ctx, store, "nonexistent-id"); !errors.Is(err, ErrAPIKeyNotFound) {
		t.Fatalf("RevokeAPIKey() error = %v, want ErrAPIKeyNotFound", err)
	}
}

package auth

import (
	"context"
	"errors"
	"testing"

	"veyra/internal/engine/storage"
)

func newTestStore(t *testing.T) *storage.Storage {
	t.Helper()
	ctx := context.Background()
	s, err := storage.Open(ctx, t.TempDir(), storage.Options{})
	if err != nil {
		t.Fatalf("storage.Open() error: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestCreateUser_And_VerifyPassword(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)

	if err := CreateUser(ctx, store, "alice", "s3cret", "ReadWrite"); err != nil {
		t.Fatalf("CreateUser() error: %v", err)
	}

	role, err := VerifyPassword(ctx, store, "alice", "s3cret")
	if err != nil {
		t.Fatalf("VerifyPassword() error: %v", err)
	}
	if role != "ReadWrite" {
		t.Errorf("role = %q, want ReadWrite", role)
	}
}

func TestVerifyPassword_RejectsWrongPassword(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	CreateUser(ctx, store, "alice", "s3cret", "ReadWrite")

	_, err := VerifyPassword(ctx, store, "alice", "wrong")
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("VerifyPassword() error = %v, want ErrInvalidCredentials", err)
	}
}

func TestVerifyPassword_RejectsUnknownUser(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)

	_, err := VerifyPassword(ctx, store, "nobody", "x")
	if !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("VerifyPassword() error = %v, want ErrUserNotFound", err)
	}
}

func TestCreateUser_RejectsDuplicate(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	CreateUser(ctx, store, "alice", "s3cret", "ReadWrite")

	err := CreateUser(ctx, store, "alice", "other", "ReadOnly")
	if !errors.Is(err, ErrUserAlreadyExists) {
		t.Fatalf("CreateUser() (duplicate) error = %v, want ErrUserAlreadyExists", err)
	}
}

func TestPasswordsAreHashedNotStoredInPlaintext(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	CreateUser(ctx, store, "alice", "s3cret-plaintext", "ReadWrite")

	raw, found, err := store.Get(ctx, credentialKey("alice"))
	if err != nil || !found {
		t.Fatalf("Get() found=%v err=%v", found, err)
	}
	if contains(raw, []byte("s3cret-plaintext")) {
		t.Fatal("the plaintext password appears verbatim in stored data")
	}
}

func contains(haystack, needle []byte) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		match := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func TestRotatePassword_OldPasswordNoLongerWorks(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	CreateUser(ctx, store, "alice", "old-pass", "ReadWrite")

	if err := RotatePassword(ctx, store, "alice", "new-pass"); err != nil {
		t.Fatalf("RotatePassword() error: %v", err)
	}

	if _, err := VerifyPassword(ctx, store, "alice", "old-pass"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("VerifyPassword(old) error = %v, want ErrInvalidCredentials", err)
	}
	role, err := VerifyPassword(ctx, store, "alice", "new-pass")
	if err != nil || role != "ReadWrite" {
		t.Errorf("VerifyPassword(new) role=%q err=%v, want ReadWrite/nil", role, err)
	}
}

func TestDeleteUser(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	CreateUser(ctx, store, "alice", "pass", "ReadWrite")

	if err := DeleteUser(ctx, store, "alice"); err != nil {
		t.Fatalf("DeleteUser() error: %v", err)
	}
	if _, err := VerifyPassword(ctx, store, "alice", "pass"); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("VerifyPassword() after delete error = %v, want ErrUserNotFound", err)
	}
}

func TestListUsers_ReturnsEveryUserWithRoleButNotCredentials(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	CreateUser(ctx, store, "alice", "pass1234", "ReadWrite")
	CreateUser(ctx, store, "bob", "pass5678", "ReadOnly")
	// Non-credential data in the same storage must not be mistaken for
	// a user (ListUsers scans the whole keyspace and filters by the
	// credential namespace's key prefix).
	if err := store.Put(ctx, []byte("some-unrelated-document-key"), []byte(`{"not":"a user"}`)); err != nil {
		t.Fatalf("Put() error: %v", err)
	}

	users, err := ListUsers(ctx, store)
	if err != nil {
		t.Fatalf("ListUsers() error: %v", err)
	}
	if len(users) != 2 {
		t.Fatalf("len(users) = %d, want 2 (got %+v)", len(users), users)
	}
	byName := map[string]string{}
	for _, u := range users {
		byName[u.Username] = u.Role
	}
	if byName["alice"] != "ReadWrite" || byName["bob"] != "ReadOnly" {
		t.Errorf("ListUsers() = %+v, want alice=ReadWrite bob=ReadOnly", users)
	}
}

func TestListUsers_ExcludesDeletedUsers(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	CreateUser(ctx, store, "alice", "pass1234", "ReadWrite")
	CreateUser(ctx, store, "bob", "pass5678", "ReadOnly")
	if err := DeleteUser(ctx, store, "bob"); err != nil {
		t.Fatalf("DeleteUser() error: %v", err)
	}

	users, err := ListUsers(ctx, store)
	if err != nil {
		t.Fatalf("ListUsers() error: %v", err)
	}
	if len(users) != 1 || users[0].Username != "alice" {
		t.Errorf("ListUsers() = %+v, want only alice", users)
	}
}

func TestCredentials_SurviveRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	s1, err := storage.Open(ctx, dir, storage.Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	if err := CreateUser(ctx, s1, "alice", "s3cret", "ReadWrite"); err != nil {
		t.Fatalf("CreateUser() error: %v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	s2, err := storage.Open(ctx, dir, storage.Options{})
	if err != nil {
		t.Fatalf("reopening: %v", err)
	}
	defer s2.Close()

	role, err := VerifyPassword(ctx, s2, "alice", "s3cret")
	if err != nil || role != "ReadWrite" {
		t.Errorf("VerifyPassword() after restart role=%q err=%v", role, err)
	}
}

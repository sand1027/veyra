package document

import (
	"sync"
	"testing"
)

func TestID_StringParseRoundTrip(t *testing.T) {
	id := NewID()
	s := id.String()
	parsed, err := ParseID(s)
	if err != nil {
		t.Fatalf("ParseID(%q) error: %v", s, err)
	}
	if parsed != id {
		t.Errorf("ParseID(String()) = %v, want original %v", parsed, id)
	}
}

func TestID_ParseID_RejectsInvalidInput(t *testing.T) {
	cases := []string{"", "too-short", "zz" + NewID().String()[2:], "not-hex-chars-000000000000000000"}
	for _, s := range cases {
		if _, err := ParseID(s); err == nil {
			t.Errorf("ParseID(%q) succeeded, want error", s)
		}
	}
}

func TestID_IsZero(t *testing.T) {
	var zero ID
	if !zero.IsZero() {
		t.Error("zero-value ID.IsZero() = false, want true")
	}
	if NewID().IsZero() {
		t.Error("NewID().IsZero() = true, want false")
	}
}

func TestID_UniqueUnderConcurrentGeneration(t *testing.T) {
	const (
		goroutines     = 50
		idsPerGoroutine = 500
	)

	var mu sync.Mutex
	seen := make(map[ID]bool, goroutines*idsPerGoroutine)

	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids := make([]ID, idsPerGoroutine)
			for i := range ids {
				ids[i] = NewID()
			}
			mu.Lock()
			defer mu.Unlock()
			for _, id := range ids {
				if seen[id] {
					t.Errorf("duplicate ID generated: %s", id)
				}
				seen[id] = true
			}
		}()
	}
	wg.Wait()

	if len(seen) != goroutines*idsPerGoroutine {
		t.Errorf("generated %d unique IDs, want %d", len(seen), goroutines*idsPerGoroutine)
	}
}

func TestID_TimestampIsReasonable(t *testing.T) {
	id := NewID()
	ts := id.Timestamp()
	if ts.Year() < 2020 || ts.Year() > 2100 {
		t.Errorf("Timestamp() = %v, looks implausible", ts)
	}
}

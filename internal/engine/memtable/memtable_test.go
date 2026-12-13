package memtable

import (
	"fmt"
	"sync"
	"testing"
)

func TestPutGet_Basic(t *testing.T) {
	m := New()
	m.Put([]byte("a"), []byte("1"), 1)

	e, ok := m.Get([]byte("a"))
	if !ok {
		t.Fatal("Get() not found")
	}
	if string(e.Value) != "1" || e.Seq != 1 || e.Tombstone {
		t.Errorf("Get() = %+v, want value=1 seq=1 tombstone=false", e)
	}

	if _, ok := m.Get([]byte("missing")); ok {
		t.Error("Get() found a key that was never written")
	}
}

func TestPut_NewerSequenceWins(t *testing.T) {
	m := New()
	m.Put([]byte("a"), []byte("old"), 1)
	m.Put([]byte("a"), []byte("new"), 2)

	e, ok := m.Get([]byte("a"))
	if !ok {
		t.Fatal("Get() not found")
	}
	if string(e.Value) != "new" || e.Seq != 2 {
		t.Errorf("Get() = %+v, want the newer (seq=2) version", e)
	}
}

func TestPut_OutOfOrderSequenceStillPicksHighest(t *testing.T) {
	// Sequences are not necessarily inserted in increasing order from the
	// memtable's point of view in every call path; Get must always
	// return the highest seq regardless of insertion order.
	m := New()
	m.Put([]byte("a"), []byte("v2"), 2)
	m.Put([]byte("a"), []byte("v1"), 1)
	m.Put([]byte("a"), []byte("v3"), 3)

	e, _ := m.Get([]byte("a"))
	if string(e.Value) != "v3" || e.Seq != 3 {
		t.Errorf("Get() = %+v, want v3/seq=3", e)
	}
}

func TestDelete_RecordsTombstone(t *testing.T) {
	m := New()
	m.Put([]byte("a"), []byte("1"), 1)
	m.Delete([]byte("a"), 2)

	e, ok := m.Get([]byte("a"))
	if !ok {
		t.Fatal("Get() not found after delete; tombstones must still be visible via Get")
	}
	if !e.Tombstone || e.Seq != 2 {
		t.Errorf("Get() = %+v, want tombstone=true seq=2", e)
	}
}

func TestGetAtOrBelow_SnapshotVisibility(t *testing.T) {
	m := New()
	m.Put([]byte("a"), []byte("v1"), 1)
	m.Put([]byte("a"), []byte("v2"), 5)
	m.Put([]byte("a"), []byte("v3"), 10)

	e, ok := m.GetAtOrBelow([]byte("a"), 7)
	if !ok {
		t.Fatal("GetAtOrBelow() not found")
	}
	if string(e.Value) != "v2" || e.Seq != 5 {
		t.Errorf("GetAtOrBelow(maxSeq=7) = %+v, want v2/seq=5 (the newest version at or before the snapshot)", e)
	}

	if _, ok := m.GetAtOrBelow([]byte("a"), 0); ok {
		t.Error("GetAtOrBelow(maxSeq=0) should find nothing (no version existed yet)")
	}

	e, ok = m.GetAtOrBelow([]byte("a"), 100)
	if !ok || string(e.Value) != "v3" {
		t.Errorf("GetAtOrBelow(maxSeq=100) = %+v, want v3 (the latest)", e)
	}
}

func TestIterator_OrdersKeysAscendingAndVersionsDescending(t *testing.T) {
	m := New()
	m.Put([]byte("b"), []byte("b1"), 1)
	m.Put([]byte("a"), []byte("a1"), 2)
	m.Put([]byte("a"), []byte("a2"), 3)
	m.Put([]byte("c"), []byte("c1"), 4)

	it := m.NewIterator()
	var got []string
	for it.Next() {
		got = append(got, fmt.Sprintf("%s@%d", it.Key(), it.Seq()))
	}

	want := []string{"a@3", "a@2", "b@1", "c@4"}
	if len(got) != len(want) {
		t.Fatalf("iterated %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %s, want %s", i, got[i], want[i])
		}
	}
}

func TestLatestIterator_DedupsToNewestVersionPerKey(t *testing.T) {
	m := New()
	m.Put([]byte("a"), []byte("old"), 1)
	m.Put([]byte("a"), []byte("new"), 2)
	m.Put([]byte("b"), []byte("b1"), 3)

	it := m.NewLatestIterator()
	type kv struct {
		key string
		val string
	}
	var got []kv
	for it.Next() {
		got = append(got, kv{string(it.Key()), string(it.Value())})
	}

	want := []kv{{"a", "new"}, {"b", "b1"}}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestApproximateSize_GrowsWithData(t *testing.T) {
	m := New()
	if m.ApproximateSize() != 0 {
		t.Fatalf("ApproximateSize() of empty memtable = %d, want 0", m.ApproximateSize())
	}
	m.Put([]byte("key"), []byte("value"), 1)
	if m.ApproximateSize() == 0 {
		t.Error("ApproximateSize() did not grow after a Put")
	}
}

func TestLen_CountsVersionedEntriesNotDistinctKeys(t *testing.T) {
	m := New()
	m.Put([]byte("a"), []byte("1"), 1)
	m.Put([]byte("a"), []byte("2"), 2) // same key, new version -> new node
	m.Put([]byte("b"), []byte("3"), 3)

	if m.Len() != 3 {
		t.Errorf("Len() = %d, want 3", m.Len())
	}
}

func TestMemtable_ConcurrentPutGet(t *testing.T) {
	m := New()
	const goroutines = 20
	const keysPerGoroutine = 100

	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < keysPerGoroutine; i++ {
				key := []byte(fmt.Sprintf("g%d-k%d", g, i))
				seq := uint64(g*keysPerGoroutine + i + 1)
				m.Put(key, []byte("v"), seq)
			}
		}(g)
	}
	// Concurrent readers racing with the writers above.
	for r := 0; r < 5; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			it := m.NewIterator()
			for it.Next() {
				_ = it.Key()
				_ = it.Value()
			}
		}()
	}
	wg.Wait()

	if m.Len() != goroutines*keysPerGoroutine {
		t.Errorf("Len() = %d, want %d", m.Len(), goroutines*keysPerGoroutine)
	}
	// Spot-check a few keys are retrievable.
	for g := 0; g < goroutines; g++ {
		key := []byte(fmt.Sprintf("g%d-k%d", g, 0))
		if _, ok := m.Get(key); !ok {
			t.Errorf("Get(%s) not found after concurrent writes", key)
		}
	}
}

// TestMemtable_RandomizedModelCheck applies a long randomized sequence
// of Put/Delete operations to both a Memtable and a plain Go map used
// as the reference model (keyed by user key, tracking only the
// highest sequence number seen and its value/tombstone state — exactly
// what Get is supposed to report), then checks every key against the
// model and verifies the full iterator order is globally sorted. This
// is the property-based test called for in the project's testing
// strategy: it does not hand-pick cases, it checks an invariant
// ("Memtable always agrees with 'newest write wins'") across randomized
// input.
func TestMemtable_RandomizedModelCheck(t *testing.T) {
	rng := newLCG(42)
	m := New()

	type modelEntry struct {
		seq       uint64
		value     string
		tombstone bool
	}
	model := make(map[string]modelEntry)

	const numKeys = 25
	const numOps = 5000

	for i := 0; i < numOps; i++ {
		key := fmt.Sprintf("key-%d", rng.next()%numKeys)
		seq := uint64(i + 1) // strictly increasing, as real WAL LSNs would be
		if rng.next()%5 == 0 {
			m.Delete([]byte(key), seq)
			model[key] = modelEntry{seq: seq, tombstone: true}
		} else {
			value := fmt.Sprintf("v%d", seq)
			m.Put([]byte(key), []byte(value), seq)
			model[key] = modelEntry{seq: seq, value: value}
		}
	}

	for key, want := range model {
		got, ok := m.Get([]byte(key))
		if !ok {
			t.Fatalf("Get(%s) not found, model has %+v", key, want)
		}
		if got.Seq != want.seq || got.Tombstone != want.tombstone || (!want.tombstone && string(got.Value) != want.value) {
			t.Fatalf("Get(%s) = %+v, want seq=%d value=%q tombstone=%v", key, got, want.seq, want.value, want.tombstone)
		}
	}

	// Full iterator must be globally sorted by (key asc, seq desc).
	it := m.NewIterator()
	var prev *compositeKeyPublic
	for it.Next() {
		cur := &compositeKeyPublic{key: append([]byte(nil), it.Key()...), seq: it.Seq()}
		if prev != nil {
			if c := compareKeysForTest(*prev, *cur); c > 0 {
				t.Fatalf("iterator order violation: %+v came before %+v", prev, cur)
			}
		}
		prev = cur
	}
}

type compositeKeyPublic struct {
	key []byte
	seq uint64
}

func compareKeysForTest(a, b compositeKeyPublic) int {
	return compare(compositeKey(a), compositeKey(b))
}

// lcg is a tiny deterministic pseudo-random generator, used so the
// randomized model-check test above is fully reproducible.
type lcg struct{ state uint64 }

func newLCG(seed uint64) *lcg { return &lcg{state: seed} }

func (l *lcg) next() uint64 {
	l.state = l.state*6364136223846793005 + 1442695040888963407
	return l.state
}

func TestUpsert_SameKeyAndSeq_UpdatesInPlace(t *testing.T) {
	m := New()
	m.Put([]byte("a"), []byte("v1"), 5)
	m.Put([]byte("a"), []byte("v1-retry"), 5) // same seq, e.g. idempotent WAL replay

	if m.Len() != 1 {
		t.Fatalf("Len() = %d, want 1 (duplicate seq should update in place, not add a node)", m.Len())
	}
	e, _ := m.Get([]byte("a"))
	if string(e.Value) != "v1-retry" {
		t.Errorf("Get() = %+v, want updated value v1-retry", e)
	}
}

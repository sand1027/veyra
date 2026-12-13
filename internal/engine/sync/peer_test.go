package sync

import (
	"context"
	"math/rand"
	"testing"
	"time"

	"veyra/internal/engine/collection"
)

func newTestPeer(t *testing.T, nodeID string) *Peer {
	t.Helper()
	store := openTestStore(t)
	return NewPeer(nodeID, store, collection.New(store))
}

func TestSyncOnce_PropagatesANewInsertInBothDirections(t *testing.T) {
	ctx := context.Background()
	a := newTestPeer(t, "a")
	b := newTestPeer(t, "b")

	resA, err := a.Collections.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"})
	if err != nil {
		t.Fatalf("InsertOne(a) error: %v", err)
	}
	resB, err := b.Collections.InsertOne(ctx, "users", map[string]interface{}{"name": "Sam"})
	if err != nil {
		t.Fatalf("InsertOne(b) error: %v", err)
	}

	result, err := SyncOnce(ctx, a, b)
	if err != nil {
		t.Fatalf("SyncOnce() error: %v", err)
	}
	if result.AppliedFromAToB != 1 || result.AppliedFromBToA != 1 || result.Conflicts != 0 {
		t.Errorf("result = %+v, want 1 applied each way, 0 conflicts", result)
	}

	if _, found, err := b.Collections.FindOne(ctx, "users", collection.Filter{"_id": resA.InsertedID}); err != nil || !found {
		t.Fatalf("b missing a's document: found=%v err=%v", found, err)
	}
	if _, found, err := a.Collections.FindOne(ctx, "users", collection.Filter{"_id": resB.InsertedID}); err != nil || !found {
		t.Fatalf("a missing b's document: found=%v err=%v", found, err)
	}
}

func TestSyncOnce_IsIdempotent(t *testing.T) {
	ctx := context.Background()
	a := newTestPeer(t, "a")
	b := newTestPeer(t, "b")

	if _, err := a.Collections.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"}); err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if _, err := SyncOnce(ctx, a, b); err != nil {
		t.Fatalf("SyncOnce() #1 error: %v", err)
	}
	result, err := SyncOnce(ctx, a, b)
	if err != nil {
		t.Fatalf("SyncOnce() #2 error: %v", err)
	}
	if result.AppliedFromAToB != 0 || result.AppliedFromBToA != 0 || result.Conflicts != 0 {
		t.Errorf("second SyncOnce() = %+v, want all zero (nothing new)", result)
	}
}

func TestSyncOnce_DeleteReplicates(t *testing.T) {
	ctx := context.Background()
	a := newTestPeer(t, "a")
	b := newTestPeer(t, "b")

	res, err := a.Collections.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if _, err := SyncOnce(ctx, a, b); err != nil {
		t.Fatalf("SyncOnce() #1 error: %v", err)
	}
	if _, found, _ := b.Collections.FindOne(ctx, "users", collection.Filter{"_id": res.InsertedID}); !found {
		t.Fatal("b never got a's insert")
	}

	if _, err := a.Collections.DeleteOne(ctx, "users", collection.Filter{"_id": res.InsertedID}); err != nil {
		t.Fatalf("DeleteOne() error: %v", err)
	}
	if _, err := SyncOnce(ctx, a, b); err != nil {
		t.Fatalf("SyncOnce() #2 error: %v", err)
	}
	if _, found, err := b.Collections.FindOne(ctx, "users", collection.Filter{"_id": res.InsertedID}); err != nil || found {
		t.Fatalf("b.FindOne() after replicated delete = found=%v err=%v, want found=false", found, err)
	}
}

func TestSyncOnce_CausalUpdatePropagatesWithoutConflict(t *testing.T) {
	// b receives a's insert, then a updates it again — that update
	// causally follows from a document b already has (a's vector
	// dominates), so it must apply cleanly with no conflict, even
	// though both "versions" originated on the same node.
	ctx := context.Background()
	a := newTestPeer(t, "a")
	b := newTestPeer(t, "b")

	res, err := a.Collections.InsertOne(ctx, "accounts", map[string]interface{}{"balance": int64(100)})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if _, err := SyncOnce(ctx, a, b); err != nil {
		t.Fatalf("SyncOnce() #1 error: %v", err)
	}

	if _, err := a.Collections.UpdateOne(ctx, "accounts", collection.Filter{"_id": res.InsertedID}, collection.Update{Set: map[string]interface{}{"balance": int64(90)}}); err != nil {
		t.Fatalf("UpdateOne() error: %v", err)
	}
	result, err := SyncOnce(ctx, a, b)
	if err != nil {
		t.Fatalf("SyncOnce() #2 error: %v", err)
	}
	if result.Conflicts != 0 {
		t.Errorf("Conflicts = %d, want 0 (causal update, not concurrent)", result.Conflicts)
	}

	doc, found, err := b.Collections.FindOne(ctx, "accounts", collection.Filter{"_id": res.InsertedID})
	if err != nil || !found {
		t.Fatalf("FindOne() found=%v err=%v", found, err)
	}
	if bal, _ := doc.Get("balance"); mustInt64(bal) != 90 {
		t.Errorf("balance = %v, want 90", bal)
	}
}

func TestSyncOnce_ConcurrentEditsAreDetectedAndResolvedByLWW(t *testing.T) {
	ctx := context.Background()
	a := newTestPeer(t, "a")
	b := newTestPeer(t, "b")

	res, err := a.Collections.InsertOne(ctx, "accounts", map[string]interface{}{"balance": int64(100)})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if _, err := SyncOnce(ctx, a, b); err != nil {
		t.Fatalf("SyncOnce() #1 (initial propagation) error: %v", err)
	}

	// Now both sides edit the SAME document independently, offline
	// relative to each other (no sync between these two writes).
	if _, err := a.Collections.UpdateOne(ctx, "accounts", collection.Filter{"_id": res.InsertedID}, collection.Update{Set: map[string]interface{}{"balance": int64(80)}}); err != nil {
		t.Fatalf("UpdateOne(a) error: %v", err)
	}
	time.Sleep(2 * time.Millisecond) // ensure b's wall-clock write timestamp is strictly later
	if _, err := b.Collections.UpdateOne(ctx, "accounts", collection.Filter{"_id": res.InsertedID}, collection.Update{Set: map[string]interface{}{"balance": int64(120)}}); err != nil {
		t.Fatalf("UpdateOne(b) error: %v", err)
	}

	result, err := SyncOnce(ctx, a, b)
	if err != nil {
		t.Fatalf("SyncOnce() #2 (reconnect) error: %v", err)
	}
	if result.Conflicts == 0 {
		t.Fatal("Conflicts = 0, want at least 1 (concurrent edits to the same document)")
	}

	// LWW: b's edit (later wall-clock time) must win on both sides.
	for _, p := range []*Peer{a, b} {
		doc, found, err := p.Collections.FindOne(ctx, "accounts", collection.Filter{"_id": res.InsertedID})
		if err != nil || !found {
			t.Fatalf("%s: FindOne() found=%v err=%v", p.NodeID, found, err)
		}
		if bal, _ := doc.Get("balance"); mustInt64(bal) != 120 {
			t.Errorf("%s: balance = %v, want 120 (b's later write should win)", p.NodeID, bal)
		}
	}
}

func TestSyncOnce_ConcurrentEditsConvergeToTheSameWinnerRegardlessOfSyncDirection(t *testing.T) {
	// Running SyncOnce(a, b) vs SyncOnce(b, a) must not change which
	// side's edit wins — LWW's outcome depends only on the documents'
	// own (timestamp, nodeID), never on which peer initiated sync.
	for _, reversed := range []bool{false, true} {
		a := newTestPeer(t, "a")
		b := newTestPeer(t, "b")
		ctx := context.Background()

		res, err := a.Collections.InsertOne(ctx, "accounts", map[string]interface{}{"balance": int64(100)})
		if err != nil {
			t.Fatalf("InsertOne() error: %v", err)
		}
		if _, err := SyncOnce(ctx, a, b); err != nil {
			t.Fatalf("SyncOnce() #1 error: %v", err)
		}

		if _, err := a.Collections.UpdateOne(ctx, "accounts", collection.Filter{"_id": res.InsertedID}, collection.Update{Set: map[string]interface{}{"balance": int64(80)}}); err != nil {
			t.Fatalf("UpdateOne(a) error: %v", err)
		}
		time.Sleep(2 * time.Millisecond)
		if _, err := b.Collections.UpdateOne(ctx, "accounts", collection.Filter{"_id": res.InsertedID}, collection.Update{Set: map[string]interface{}{"balance": int64(120)}}); err != nil {
			t.Fatalf("UpdateOne(b) error: %v", err)
		}

		if reversed {
			if _, err := SyncOnce(ctx, b, a); err != nil {
				t.Fatalf("SyncOnce(b, a) error: %v", err)
			}
		} else {
			if _, err := SyncOnce(ctx, a, b); err != nil {
				t.Fatalf("SyncOnce(a, b) error: %v", err)
			}
		}

		doc, found, err := a.Collections.FindOne(ctx, "accounts", collection.Filter{"_id": res.InsertedID})
		if err != nil || !found {
			t.Fatalf("FindOne() found=%v err=%v", found, err)
		}
		if bal, _ := doc.Get("balance"); mustInt64(bal) != 120 {
			t.Errorf("reversed=%v: balance = %v, want 120 regardless of sync call direction", reversed, bal)
		}
	}
}

func TestSyncOnce_DeterministicAcrossRandomizedSyncOrdering(t *testing.T) {
	// Three nodes make a mix of concurrent edits to overlapping
	// documents, then sync pairwise in a randomized order, repeated
	// across several random seeds — the final converged state must be
	// identical every time, since LWW resolution is a pure function of
	// each document's own (timestamp, nodeID), not of sync ordering.
	type edit struct {
		node    int
		docIdx  int
		balance int64
	}

	// The edit sequence itself (which node edits which document, with
	// what value, in what order) is FIXED across every run — that is
	// what pins down a single well-defined expected winner per
	// document (the last edit applied in wall-clock time). Only the
	// pairwise SYNC ordering varies per run (seeded differently); what
	// this test checks is that varying *that* never changes the
	// outcome.
	fixedEdits := []edit{
		{node: 0, docIdx: 0, balance: 10}, {node: 1, docIdx: 0, balance: 20}, {node: 2, docIdx: 0, balance: 30},
		{node: 2, docIdx: 1, balance: 40}, {node: 0, docIdx: 1, balance: 50}, {node: 1, docIdx: 1, balance: 60},
		{node: 1, docIdx: 2, balance: 70}, {node: 2, docIdx: 2, balance: 80}, {node: 0, docIdx: 2, balance: 90},
	}
	// Expected winner per docIdx: the last edit in fixedEdits for that
	// doc — doc0 -> 30, doc1 -> 60, doc2 -> 90.
	wantByDocIdx := map[int]int64{0: 30, 1: 60, 2: 90}

	runOnce := func(seed int64) []int64 {
		rng := rand.New(rand.NewSource(seed))
		nodes := []*Peer{newTestPeer(t, "n0"), newTestPeer(t, "n1"), newTestPeer(t, "n2")}
		ctx := context.Background()

		var ids []string
		for i := 0; i < 3; i++ {
			res, err := nodes[0].Collections.InsertOne(ctx, "docs", map[string]interface{}{"balance": int64(0)})
			if err != nil {
				t.Fatalf("InsertOne() error: %v", err)
			}
			ids = append(ids, res.InsertedID)
		}
		syncAllPairs(t, nodes)

		for _, e := range fixedEdits {
			if _, err := nodes[e.node].Collections.UpdateOne(ctx, "docs", collection.Filter{"_id": ids[e.docIdx]}, collection.Update{Set: map[string]interface{}{"balance": e.balance}}); err != nil {
				t.Fatalf("UpdateOne() error: %v", err)
			}
			time.Sleep(time.Millisecond) // distinct wall-clock timestamps, applied in the same fixed order every run
		}

		// Only this part varies per run: the pairwise sync order and
		// round count.
		pairs := [][2]int{{0, 1}, {1, 2}, {0, 2}}
		rng.Shuffle(len(pairs), func(i, j int) { pairs[i], pairs[j] = pairs[j], pairs[i] })
		rounds := 1 + rng.Intn(3)
		for round := 0; round < rounds; round++ {
			for _, p := range pairs {
				if _, err := SyncOnce(ctx, nodes[p[0]], nodes[p[1]]); err != nil {
					t.Fatalf("SyncOnce() error: %v", err)
				}
			}
		}

		result := make([]int64, len(ids))
		for i, id := range ids {
			doc, found, err := nodes[0].Collections.FindOne(ctx, "docs", collection.Filter{"_id": id})
			if err != nil || !found {
				t.Fatalf("FindOne() found=%v err=%v", found, err)
			}
			bal, _ := doc.Get("balance")
			result[i] = mustInt64(bal)
		}
		return result
	}

	want := []int64{wantByDocIdx[0], wantByDocIdx[1], wantByDocIdx[2]}
	for run := 0; run < 6; run++ {
		got := runOnce(int64(run) * 97)
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("run %d (seed %d): doc %d converged to %d, want %d (regardless of sync ordering)", run, int64(run)*97, i, got[i], want[i])
			}
		}
	}
}

// syncAllPairs runs SyncOnce across every pair of nodes until no pair
// applies anything new, so every node converges to the full set of
// documents before the test's actual concurrent-edit phase begins.
func syncAllPairs(t *testing.T, nodes []*Peer) {
	t.Helper()
	ctx := context.Background()
	for i := 0; i < len(nodes); i++ {
		for j := i + 1; j < len(nodes); j++ {
			if _, err := SyncOnce(ctx, nodes[i], nodes[j]); err != nil {
				t.Fatalf("SyncOnce() error: %v", err)
			}
		}
	}
}

func TestPeer_Status_ReportsPendingLocalChanges(t *testing.T) {
	ctx := context.Background()
	a := newTestPeer(t, "a")
	b := newTestPeer(t, "b")

	status, err := a.Status(ctx, b.NodeID)
	if err != nil {
		t.Fatalf("Status() error: %v", err)
	}
	if !status.LastSyncAt.IsZero() {
		t.Errorf("LastSyncAt = %v, want zero (never synced)", status.LastSyncAt)
	}
	if status.PendingLocalChanges != 0 {
		t.Errorf("PendingLocalChanges = %d, want 0 (no local writes yet)", status.PendingLocalChanges)
	}

	if _, err := a.Collections.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"}); err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	status, err = a.Status(ctx, b.NodeID)
	if err != nil {
		t.Fatalf("Status() error: %v", err)
	}
	if status.PendingLocalChanges != 1 {
		t.Errorf("PendingLocalChanges = %d, want 1", status.PendingLocalChanges)
	}

	if _, err := SyncOnce(ctx, a, b); err != nil {
		t.Fatalf("SyncOnce() error: %v", err)
	}
	status, err = a.Status(ctx, b.NodeID)
	if err != nil {
		t.Fatalf("Status() after sync error: %v", err)
	}
	if status.PendingLocalChanges != 0 {
		t.Errorf("PendingLocalChanges after sync = %d, want 0", status.PendingLocalChanges)
	}
	if status.LastSyncAt.IsZero() {
		t.Error("LastSyncAt is zero after a successful sync, want it set")
	}
}

func mustInt64(v interface{ AsInt64() (int64, bool) }) int64 {
	i, _ := v.AsInt64()
	return i
}

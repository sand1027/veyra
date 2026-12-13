package sync

import (
	"context"
	"testing"
)

func TestLWWResolver_LaterTimestampWins(t *testing.T) {
	r := LWWResolver{}
	decision, err := r.Resolve(context.Background(), ResolveInput{
		Local:  DocState{NodeID: "a", Timestamp: 100},
		Remote: DocState{NodeID: "b", Timestamp: 200},
	})
	if err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	if decision != KeepRemote {
		t.Errorf("decision = %v, want KeepRemote (later timestamp)", decision)
	}
}

func TestLWWResolver_EqualTimestampsBreakTieByNodeID(t *testing.T) {
	r := LWWResolver{}
	decision, err := r.Resolve(context.Background(), ResolveInput{
		Local:  DocState{NodeID: "alice", Timestamp: 100},
		Remote: DocState{NodeID: "bob", Timestamp: 100},
	})
	if err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	if decision != KeepRemote { // "bob" > "alice" lexically
		t.Errorf("decision = %v, want KeepRemote ('bob' > 'alice')", decision)
	}

	decision2, err := r.Resolve(context.Background(), ResolveInput{
		Local:  DocState{NodeID: "bob", Timestamp: 100},
		Remote: DocState{NodeID: "alice", Timestamp: 100},
	})
	if err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	if decision2 != KeepLocal {
		t.Errorf("decision = %v, want KeepLocal ('bob' > 'alice')", decision2)
	}
}

func TestLWWResolver_IsDeterministicRegardlessOfWhichSideIsCalledLocal(t *testing.T) {
	r := LWWResolver{}
	x := DocState{NodeID: "x", Timestamp: 50}
	y := DocState{NodeID: "y", Timestamp: 75}

	d1, _ := r.Resolve(context.Background(), ResolveInput{Local: x, Remote: y})
	d2, _ := r.Resolve(context.Background(), ResolveInput{Local: y, Remote: x})

	// Whichever call treats y as the winner must agree that y (not x)
	// is the actual higher-timestamp document, regardless of which
	// side of the call it was passed as.
	yWonAsRemote := d1 == KeepRemote
	yWonAsLocal := d2 == KeepLocal
	if yWonAsRemote != yWonAsLocal {
		t.Errorf("resolver disagreed about the winner depending on call orientation: d1=%v d2=%v", d1, d2)
	}
}

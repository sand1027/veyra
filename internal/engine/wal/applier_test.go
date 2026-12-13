package wal

import "testing"

func TestApplier_PlainRecordAppliesImmediately(t *testing.T) {
	a := NewApplier()
	applied := a.Feed(Record{LSN: 1, Type: RecordPut, Key: []byte("a"), Value: []byte("1")})
	if len(applied) != 1 || string(applied[0].Key) != "a" {
		t.Fatalf("Feed() = %+v, want the record applied immediately", applied)
	}
	if a.Pending() != 0 {
		t.Errorf("Pending() = %d, want 0", a.Pending())
	}
}

func TestApplier_TransactionalOpsBufferUntilCommit(t *testing.T) {
	a := NewApplier()
	if applied := a.Feed(Record{LSN: 1, Type: RecordTxnBegin}); len(applied) != 0 {
		t.Errorf("TXN_BEGIN returned %+v, want nothing applied yet", applied)
	}
	if a.Pending() != 1 {
		t.Fatalf("Pending() = %d, want 1 after TXN_BEGIN", a.Pending())
	}

	if applied := a.Feed(Record{LSN: 2, Type: RecordPut, TxnID: 1, Key: []byte("a"), Value: []byte("1")}); len(applied) != 0 {
		t.Errorf("buffered put returned %+v, want nothing applied yet", applied)
	}
	if applied := a.Feed(Record{LSN: 3, Type: RecordPut, TxnID: 1, Key: []byte("b"), Value: []byte("2")}); len(applied) != 0 {
		t.Errorf("buffered put returned %+v, want nothing applied yet", applied)
	}

	applied := a.Feed(Record{LSN: 4, Type: RecordTxnCommit, TxnID: 1})
	if len(applied) != 2 {
		t.Fatalf("TXN_COMMIT returned %d records, want 2", len(applied))
	}
	for _, rec := range applied {
		if rec.LSN != 4 {
			t.Errorf("applied record %q has LSN %d, want the commit's LSN 4", rec.Key, rec.LSN)
		}
	}
	if a.Pending() != 0 {
		t.Errorf("Pending() = %d after commit, want 0", a.Pending())
	}
}

func TestApplier_AbortDiscardsBufferedOpsEntirely(t *testing.T) {
	a := NewApplier()
	a.Feed(Record{LSN: 1, Type: RecordTxnBegin})
	a.Feed(Record{LSN: 2, Type: RecordPut, TxnID: 1, Key: []byte("a"), Value: []byte("1")})

	applied := a.Feed(Record{LSN: 3, Type: RecordTxnAbort, TxnID: 1})
	if len(applied) != 0 {
		t.Errorf("TXN_ABORT returned %+v, want nothing applied", applied)
	}
	if a.Pending() != 0 {
		t.Errorf("Pending() = %d after abort, want 0", a.Pending())
	}
}

func TestApplier_IndependentTransactionsDoNotInterfere(t *testing.T) {
	a := NewApplier()
	a.Feed(Record{LSN: 1, Type: RecordTxnBegin})
	a.Feed(Record{LSN: 2, Type: RecordTxnBegin})
	a.Feed(Record{LSN: 3, Type: RecordPut, TxnID: 1, Key: []byte("a"), Value: []byte("1")})
	a.Feed(Record{LSN: 4, Type: RecordPut, TxnID: 2, Key: []byte("b"), Value: []byte("2")})

	appliedTxn1 := a.Feed(Record{LSN: 5, Type: RecordTxnCommit, TxnID: 1})
	if len(appliedTxn1) != 1 || string(appliedTxn1[0].Key) != "a" {
		t.Fatalf("committing txn 1 = %+v, want just 'a'", appliedTxn1)
	}
	if a.Pending() != 1 {
		t.Fatalf("Pending() = %d, want 1 (txn 2 still open)", a.Pending())
	}

	appliedTxn2 := a.Feed(Record{LSN: 6, Type: RecordTxnAbort, TxnID: 2})
	if len(appliedTxn2) != 0 {
		t.Errorf("aborting txn 2 = %+v, want nothing applied", appliedTxn2)
	}
	if a.Pending() != 0 {
		t.Errorf("Pending() = %d, want 0", a.Pending())
	}
}

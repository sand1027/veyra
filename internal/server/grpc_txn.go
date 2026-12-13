package server

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"veyra/internal/engine/document"
	"veyra/internal/engine/transaction"
	"veyra/internal/protocol"
	"veyra/internal/protocol/veyrapb"
)

func (s *GRPCServer) BeginTransaction(ctx context.Context, req *veyrapb.BeginTransactionRequest) (*veyrapb.BeginTransactionResponse, error) {
	db, err := s.database(ctx, req.GetDatabase())
	if err != nil {
		return nil, err
	}
	txn, err := db.Txn.Begin(ctx)
	if err != nil {
		return nil, translateError(err)
	}
	id, err := s.txns.Register(txn, req.GetDatabase())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	return &veyrapb.BeginTransactionResponse{TxnId: id}, nil
}

func (s *GRPCServer) CommitTransaction(ctx context.Context, req *veyrapb.CommitTransactionRequest) (*veyrapb.CommitTransactionResponse, error) {
	active, err := s.resolveTxn(ctx, req.GetTxnId(), "")
	if err != nil {
		return nil, err
	}
	defer s.txns.Remove(req.GetTxnId())

	if err := active.txn.Commit(ctx); err != nil {
		return nil, translateTxnError(err)
	}
	return &veyrapb.CommitTransactionResponse{}, nil
}

func (s *GRPCServer) AbortTransaction(ctx context.Context, req *veyrapb.AbortTransactionRequest) (*veyrapb.AbortTransactionResponse, error) {
	active, err := s.resolveTxn(ctx, req.GetTxnId(), "")
	if err != nil {
		return nil, err
	}
	defer s.txns.Remove(req.GetTxnId())

	if err := active.txn.Abort(ctx); err != nil {
		return nil, translateTxnError(err)
	}
	return &veyrapb.AbortTransactionResponse{}, nil
}

// resolveTxn looks up txnID, verifying it belongs to the caller's
// authenticated database (requestedDatabase, if non-empty — the
// per-op RPCs below don't carry a database field of their own since
// the transaction itself already fixes it).
func (s *GRPCServer) resolveTxn(ctx context.Context, txnID string, requestedDatabase string) (*activeTxn, error) {
	active, ok := s.txns.Get(txnID)
	if !ok {
		return nil, status.Error(codes.NotFound, "unknown or already-closed transaction")
	}
	if _, err := s.resolveSession(ctx, active.database); err != nil {
		return nil, err
	}
	if requestedDatabase != "" && requestedDatabase != active.database {
		return nil, status.Error(codes.InvalidArgument, "transaction belongs to a different database")
	}
	return active, nil
}

func translateTxnError(err error) error {
	switch {
	case err == nil:
		return nil
	case isErr(err, transaction.ErrConflict):
		return status.Error(codes.Aborted, err.Error())
	case isErr(err, transaction.ErrTooManyKeys), isErr(err, transaction.ErrEmptyKey):
		return status.Error(codes.InvalidArgument, err.Error())
	case isErr(err, transaction.ErrTimedOut):
		return status.Error(codes.DeadlineExceeded, err.Error())
	case isErr(err, transaction.ErrClosed):
		return status.Error(codes.FailedPrecondition, err.Error())
	default:
		return status.Error(codes.Internal, err.Error())
	}
}

func isErr(err, target error) bool {
	for e := err; e != nil; {
		if e == target {
			return true
		}
		u, ok := e.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		e = u.Unwrap()
	}
	return false
}

func (s *GRPCServer) TxnInsertOne(ctx context.Context, req *veyrapb.TxnInsertOneRequest) (*veyrapb.TxnInsertOneResponse, error) {
	active, err := s.resolveTxn(ctx, req.GetTxnId(), "")
	if err != nil {
		return nil, err
	}

	fields, err := documentFromProtoOrStatus(req.GetDocument())
	if err != nil {
		return nil, err
	}
	if _, ok := fields["_id"]; !ok {
		fields["_id"] = document.NewID().String()
	}
	doc, convErr := document.FromGoDocument(fields)
	if convErr != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid document: %v", convErr)
	}

	key := collectionDataKey(req.GetCollection(), doc.ID())
	if _, found, getErr := active.txn.Get(ctx, key); getErr != nil {
		return nil, status.Errorf(codes.Internal, "%v", getErr)
	} else if found {
		return nil, status.Errorf(codes.AlreadyExists, "duplicate _id %q", doc.ID())
	}

	encoded, encErr := document.MarshalDocument(doc)
	if encErr != nil {
		return nil, status.Errorf(codes.Internal, "%v", encErr)
	}
	if err := active.txn.Put(ctx, key, encoded); err != nil {
		return nil, translateTxnError(err)
	}
	return &veyrapb.TxnInsertOneResponse{InsertedId: doc.ID()}, nil
}

func (s *GRPCServer) TxnFindByID(ctx context.Context, req *veyrapb.TxnFindByIDRequest) (*veyrapb.TxnFindByIDResponse, error) {
	active, err := s.resolveTxn(ctx, req.GetTxnId(), "")
	if err != nil {
		return nil, err
	}

	key := collectionDataKey(req.GetCollection(), req.GetId())
	raw, found, err := active.txn.Get(ctx, key)
	if err != nil {
		return nil, translateTxnError(err)
	}
	if !found {
		return &veyrapb.TxnFindByIDResponse{Found: false}, nil
	}
	doc, err := decodeTxnDocument(raw)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	return &veyrapb.TxnFindByIDResponse{Document: protocol.DocumentToProto(doc), Found: true}, nil
}

func (s *GRPCServer) TxnUpdateByID(ctx context.Context, req *veyrapb.TxnUpdateByIDRequest) (*veyrapb.TxnUpdateByIDResponse, error) {
	active, err := s.resolveTxn(ctx, req.GetTxnId(), "")
	if err != nil {
		return nil, err
	}

	key := collectionDataKey(req.GetCollection(), req.GetId())
	raw, found, err := active.txn.Get(ctx, key)
	if err != nil {
		return nil, translateTxnError(err)
	}
	if !found {
		return &veyrapb.TxnUpdateByIDResponse{Found: false}, nil
	}
	doc, err := decodeTxnDocument(raw)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}

	obj := doc.Object()
	for _, f := range req.GetUnset() {
		obj = obj.Without(f)
	}
	setFields, err := objectFromProtoLoose(req.GetSet())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid update: %v", err)
	}
	for k, v := range setFields {
		val, convErr := document.FromGo(v)
		if convErr != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid update value for %q: %v", k, convErr)
		}
		obj, err = obj.With(k, val)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "%v", err)
		}
	}
	updated, err := document.FromObject(obj)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	encoded, err := document.MarshalDocument(updated)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	if err := active.txn.Put(ctx, key, encoded); err != nil {
		return nil, translateTxnError(err)
	}
	return &veyrapb.TxnUpdateByIDResponse{Found: true}, nil
}

func (s *GRPCServer) TxnDeleteByID(ctx context.Context, req *veyrapb.TxnDeleteByIDRequest) (*veyrapb.TxnDeleteByIDResponse, error) {
	active, err := s.resolveTxn(ctx, req.GetTxnId(), "")
	if err != nil {
		return nil, err
	}

	key := collectionDataKey(req.GetCollection(), req.GetId())
	_, found, err := active.txn.Get(ctx, key)
	if err != nil {
		return nil, translateTxnError(err)
	}
	if !found {
		return &veyrapb.TxnDeleteByIDResponse{Found: false}, nil
	}
	if err := active.txn.Delete(ctx, key); err != nil {
		return nil, translateTxnError(err)
	}
	return &veyrapb.TxnDeleteByIDResponse{Found: true}, nil
}

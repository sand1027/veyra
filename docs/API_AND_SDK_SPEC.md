# Veyra — API and SDK Specification

Status: Draft v1

## 1. Database Connection Protocol

The data-plane wire protocol is gRPC over TLS (plaintext allowed only for
`localhost`/Unix-socket local-mode connections, rejected by default for any
non-loopback address). Protobuf service and message definitions live in
`internal/protocol` and are the single source of truth consumed by both
`veyra-server` and `sdk/go` (no hand-maintained duplicate schemas).

Core service (abbreviated):

```protobuf
service VeyraData {
  rpc Handshake(HandshakeRequest) returns (HandshakeResponse);
  rpc Authenticate(AuthRequest) returns (AuthResponse);
  rpc InsertOne(InsertOneRequest) returns (InsertOneResponse);
  rpc InsertMany(InsertManyRequest) returns (InsertManyResponse);
  rpc Find(FindRequest) returns (stream Document);
  rpc UpdateOne(UpdateRequest) returns (UpdateResponse);
  rpc UpdateMany(UpdateRequest) returns (UpdateResponse);
  rpc DeleteOne(DeleteRequest) returns (DeleteResponse);
  rpc DeleteMany(DeleteRequest) returns (DeleteResponse);
  rpc ReplaceOne(ReplaceRequest) returns (ReplaceResponse);
  rpc BulkWrite(BulkWriteRequest) returns (BulkWriteResponse);
  rpc Aggregate(AggregateRequest) returns (stream Document);
  rpc Explain(ExplainRequest) returns (ExplainResponse);
  rpc CreateIndex(CreateIndexRequest) returns (CreateIndexResponse);
  rpc DropIndex(DropIndexRequest) returns (DropIndexResponse);
  rpc ListIndexes(ListIndexesRequest) returns (ListIndexesResponse);
  rpc BeginTransaction(BeginTxnRequest) returns (BeginTxnResponse);
  rpc CommitTransaction(CommitTxnRequest) returns (CommitTxnResponse);
  rpc AbortTransaction(AbortTxnRequest) returns (AbortTxnResponse);
  rpc Watch(WatchRequest) returns (stream ChangeEvent);
  rpc ReplicationStream(stream ReplicaPosition) returns (stream WalRecord); // node-to-node only
}
```

## 2. Connection URL Format

```
veyra://[username:password@]host[:port]/database[?param=value&...]
```

- Default port `7000`.
- Parameters: `tls=true|false` (default `true` for non-loopback hosts),
  `tlsCaFile=<path>`, `connectTimeoutMs=<n>`, `replicaPreference=primary|any`
  (read routing hint for replica-aware clients).
- Credentials in the URL are supported for local/dev convenience but are
  **never** logged verbatim — the SDK and server redact the
  `username:password@` segment in any log line or error message that
  includes the URL (engineering standard: never log secrets).
- Cloud-issued URLs omit inline credentials; credentials are supplied via
  `WithCredentials` (§7) so they don't end up in shell history / process
  listings as often as an inline URL would.

## 3. Authentication Protocol

1. Client opens a TLS connection and sends `Handshake` (protocol version,
   client identity string).
2. Server responds with its negotiated protocol version (§9) or a version
   mismatch error.
3. Client sends `Authenticate` with either `{username, password}` or
   `{apiKey}` (API keys are a control-plane concept proxied through for
   cloud-dashboard-originated connections; direct SDK connections to a
   database use username/password credentials).
4. Server validates via `internal/auth` against the database's credential
   store, returns a short-lived session token bound to the TCP/TLS
   connection (not reusable on a different connection) plus the resolved
   RBAC role for this credential.
5. All subsequent RPCs on that connection are authorized using the
   session's resolved role; no per-call credential resend.

## 4. Collection API

```protobuf
rpc CreateCollection(CreateCollectionRequest) returns (CreateCollectionResponse);
rpc DropCollection(DropCollectionRequest) returns (DropCollectionResponse);
rpc ListCollections(ListCollectionsRequest) returns (ListCollectionsResponse);
```

## 5. CRUD API

Maps directly to `PRODUCT_SPEC.md` §5.1; request/response shapes carry a
`Document` type that is the protobuf representation of Veyra's versioned
document format (binary, defined in the storage engine's document model, not
re-specified here — see `STORAGE_ENGINE_DESIGN.md` for the on-disk format and
`internal/protocol` for the wire mapping between the two).

## 6. Query API

`Find` takes a `Query` message (filter tree, projection, sort, limit, skip,
or an opaque pagination cursor from a previous response) and returns a
server-streamed sequence of `Document`s, terminated by a final message
carrying the next cursor token (or none, if exhausted) — this is the
transport for the cursor-based pagination required by
`PRODUCT_SPEC.md` §5.2. `Explain` takes the same `Query` plus an
`analyze: bool` flag and returns the structured plan described in
`QUERY_ENGINE_DESIGN.md` §11.

## 7. Go SDK

```go
client, err := veyra.Connect(ctx, "veyra://localhost:7000",
    veyra.WithCredentials(username, password),
)
if err != nil { /* connection/auth error */ }
defer client.Close(ctx)

db := client.Database("app")
users := db.Collection("users")

_, err = users.InsertOne(ctx, map[string]interface{}{
    "name": "Alex",
    "age":  24,
})

cursor, err := users.Find(ctx, veyra.Filter{
    "age": veyra.Gt(20),
}, veyra.WithSort(veyra.Asc("name")), veyra.WithLimit(50))
defer cursor.Close(ctx)
for cursor.Next(ctx) {
    var doc map[string]interface{}
    _ = cursor.Decode(&doc)
}

// Transactions
err = client.WithTransaction(ctx, func(txCtx context.Context) error {
    if _, err := users.UpdateOne(txCtx, veyra.Filter{"_id": id1}, veyra.Set{"balance": 90}); err != nil {
        return err
    }
    _, err := users.UpdateOne(txCtx, veyra.Filter{"_id": id2}, veyra.Set{"balance": 110})
    return err
})

// Change streams
stream, err := users.Watch(ctx, veyra.WatchOptions{ResumeAfter: lastSeq})
defer stream.Close(ctx)
for stream.Next(ctx) {
    evt := stream.Event()
    // evt.Op, evt.Before, evt.After, evt.Seq
}

// Indexes
_, err = users.Indexes().Create(ctx, veyra.IndexModel{
    Keys:   veyra.Compound(veyra.Asc("status"), veyra.Asc("createdAt")),
    Unique: false,
})

// Aggregation
cursor, err = users.Aggregate(ctx, veyra.Pipeline{
    {"$match": veyra.Filter{"status": "active"}},
    {"$group": veyra.M{"_id": "$country", "count": veyra.M{"$sum": 1}}},
})
```

### 7.1 Error handling

Every SDK call returns a Go `error`; wire-level errors are wrapped in a
`*veyra.Error` carrying a stable `Code` (§10) and a human-readable message,
so callers can `errors.As` to branch on error kind (e.g. retry on
`CodeTransactionConflict`, fail fast on `CodeAuthFailed`). The SDK never
panics on a server-returned error.

### 7.2 Context and cancellation

Every SDK method takes a `context.Context` as its first argument and
respects cancellation/deadlines by canceling the underlying gRPC call — no
SDK method blocks past its context's deadline.

## 8. Index Management, Aggregation, Transaction, Change Stream, Replication, Administrative APIs

Each is a thin SDK wrapper over the corresponding gRPC calls in §1; full
request/response field definitions live in the `internal/protocol` `.proto`
sources (generated reference docs produced from them, not duplicated by
hand here to avoid drift). Administrative APIs (backup trigger, instance
health, metrics scrape endpoint) are deliberately **not** exposed through
`sdk/go` — they're control-plane/`veyra-cli` concerns, keeping the
application-facing SDK free of operational surface area.

## 9. Versioning and Compatibility

- The wire protocol carries an explicit version number negotiated at
  `Handshake` (§3 step 2). `veyra-server` supports the current version and
  at least one prior minor version, allowing a slightly older SDK to keep
  working across a server upgrade.
- `sdk/go` is versioned independently (Go module versioning,
  semver) from `veyra-server`; breaking protocol changes bump the protocol's
  major version and are called out in both the server's and SDK's changelog.
- On-disk format versioning is covered in `STORAGE_ENGINE_DESIGN.md` §10 and
  is independent of wire-protocol versioning (a server can upgrade its wire
  protocol without a storage format migration, and vice versa).

## 10. Error Codes

| Code | Meaning |
|---|---|
| `CodeAuthFailed` | Invalid credentials or expired session. |
| `CodeUnauthorized` | Authenticated but RBAC role lacks permission for the requested operation. |
| `CodeNotFound` | Database/collection/index/document not found. |
| `CodeAlreadyExists` | Duplicate collection/index name, or unique-index violation. |
| `CodeInvalidQuery` | Query failed validation (`QUERY_ENGINE_DESIGN.md` §3). |
| `CodeTransactionConflict` | OCC write-write conflict at commit (`TRANSACTIONS_AND_CONCURRENCY.md` §3.4); retryable. |
| `CodeTransactionTooLarge` | Exceeded bounded transaction size/duration (§3.2 of the same doc). |
| `CodeResourceExhausted` | Memory budget, connection limit, or quota exceeded. |
| `CodeCheckpointTooOld` | Change-stream resume position fell outside retention (`CDC_AND_REPLICATION.md` §5). |
| `CodeUnavailable` | Node unreachable/shutting down; retryable. |
| `CodeInternal` | Unexpected server-side error (logged server-side with a correlation ID included in the client-visible message). |

Every error code is stable across protocol minor versions (§9) — callers can
depend on them for retry/branch logic without a version gate.

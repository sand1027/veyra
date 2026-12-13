# ADR-0004: gRPC for the Data-Plane Wire Protocol

Status: Accepted
Date: Stage A planning

## Context

The data-plane protocol between client SDKs and `veyra-server` (and between
primary and replica nodes) needs a concrete transport: a custom binary
protocol, HTTP/JSON REST, or gRPC/protobuf.

## Decision

gRPC with protobuf-defined messages for the data-plane API (CRUD, query,
transactions, change streams, replication) and for node-to-node
replication. HTTP/REST is used instead for the control-plane management API
(`CLOUD_PLATFORM_DESIGN.md`, `internal/controlplane`), per the project's
stated stack split.

## Alternatives Considered

1. **Custom binary protocol over raw TCP.**
   - Pros: maximum control over wire format and framing.
   - Cons: requires hand-building connection multiplexing, streaming,
     flow control, and schema evolution/versioning — all of which gRPC/
     HTTP2 already provides correctly; no compensating benefit for this
     project's goals (the database *engine* is where from-scratch
     implementation effort belongs, not the RPC transport).
2. **HTTP/JSON REST for the data plane too.**
   - Pros: simplest to debug with generic tools (curl); one transport
     technology for both planes.
   - Cons: no native bidirectional streaming (needed for `Watch`/change
     streams and `ReplicationStream`) without falling back to
     long-polling or WebSockets layered awkwardly on top; less efficient
     serialization for high-throughput CRUD; weaker contract/versioning
     story than protobuf for a wire protocol intended to support multiple
     SDKs over time (`API_AND_SDK_SPEC.md` §9).

## Consequences

- `internal/protocol` becomes the single source of truth for request/
  response shapes shared by `veyra-server` and `sdk/go`, generated from
  `.proto` sources rather than hand-duplicated.
- Streaming RPCs (`Find`, `Aggregate`, `Watch`, `ReplicationStream`) map
  naturally onto gRPC server-streaming/bidirectional-streaming, avoiding a
  bespoke streaming protocol on top of REST.
- The control plane's REST API (dashboard-facing) and the data plane's
  gRPC API are two different protocols by design — the dashboard never
  talks gRPC directly to a `veyra-server` instance; it always goes through
  the control plane's REST proxy (`CLOUD_PLATFORM_DESIGN.md` §5,
  `DEPLOYMENT_AND_SECURITY.md` §10), keeping exactly one path to add
  authorization checks on dashboard-driven data-plane actions.
- WebSockets/SSE are used only at the dashboard-to-control-plane edge for
  live views (`FRONTEND_DESIGN.md` §6), not as the primary data-plane
  protocol.

## Revisit Criteria

Revisit only if a concrete non-Go SDK requirement surfaces a strong need for
a REST/JSON data-plane surface (e.g. browser-direct access without a Go/gRPC-
capable runtime) — at that point, a REST gateway could be added in front of
the same gRPC service (e.g. via a transcoding proxy) without changing the
underlying protocol definitions.

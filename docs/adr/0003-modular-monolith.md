# ADR-0003: Modular Monolith Architecture

Status: Accepted
Date: Stage A planning

## Context

Veyra has three major concerns — database engine/node, control plane,
dashboard — that could be built as independently deployed microservices or
as a small number of binaries with enforced internal module boundaries.

## Decision

Modular monolith: a small number of Go binaries (`veyra-server`,
`veyra-cloud`, `veyra-cli`) plus the Next.js dashboard, with strict internal
package boundaries (`SYSTEM_ARCHITECTURE.md` §3) enforced in CI, rather than
splitting the control plane, provisioning, auth, or monitoring into separate
deployed services.

## Alternatives Considered

1. **Microservices from the start** (separate services for auth,
   provisioning, billing, monitoring, etc.).
   - Pros: independent scaling/deployment per concern; team-scaling benefit
     (not relevant at this project's size).
   - Cons: operational overhead (service discovery, distributed tracing
     across service boundaries, inter-service auth, independent deployment
     pipelines) with no corresponding benefit while the core database
     semantics are still being designed and proven; directly contradicted
     by the project's explicit instruction not to prematurely introduce
     microservices (`PRODUCT_SPEC.md`/project brief, Architecture section).
2. **Single monolithic binary with no internal boundaries** (one big
   package, or loosely organized packages with circular dependencies).
   - Pros: least upfront structure to design.
   - Cons: violates the engineering standard against giant packages with
     unrelated responsibilities; makes independent testability (a stated
     requirement) hard to achieve; makes the later extraction of
     control-plane-as-a-service (if ever needed) far more expensive.

## Consequences

- `controlplane`/`provisioning` communicate with `veyra-server` only over
  the network (gRPC), never via direct Go function calls into
  `internal/engine` — this is the one boundary kept as strict as it would
  be in a true microservices split, specifically so that extraction remains
  possible later (`SYSTEM_ARCHITECTURE.md` §3).
- Dependency-direction linting in CI enforces that `engine/*` never imports
  `server`/`controlplane`/`provisioning`, keeping the engine usable as a
  standalone embedded library independent of any server/cloud concern.
- Operationally, this means one deployable unit per binary (not per
  subsystem) through at least M16 of the roadmap; splitting the control
  plane into its own service is explicitly deferred, not designed against.

## Revisit Criteria

Revisit if/when `veyra-cloud` needs independent scaling or deployment
cadence from the provisioning/monitoring logic it currently contains in one
process — at that point, the gRPC-only boundary to `veyra-server` means
extracting `controlplane` into its own service is a deployment change, not a
rewrite.

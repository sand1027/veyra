# ADR-0008: Control Plane Metadata Stored in a Veyra System Database (Not an External RDBMS)

Status: Accepted
Date: Stage A planning

## Context

`veyra-cloud` needs a metadata store for accounts, organizations, projects,
instance records, usage counters, and backup records. The common industry
pattern is to use an external RDBMS (e.g. Postgres) for this kind of
control-plane metadata, separate from the product's own data store.

## Decision

Store control-plane metadata in a dedicated Veyra database instance (the
"system database"), per `CLOUD_PLATFORM_DESIGN.md` §1.1, rather than an
external RDBMS.

## Alternatives Considered

1. **External RDBMS (e.g. PostgreSQL) for control-plane metadata.**
   - Pros: mature, well-understood, no bootstrapping circularity; relational
     modeling fits account/org/project relationships naturally; lower risk
     while Veyra's own engine is unproven.
   - Cons: introduces a hidden dependency on another database for a core
     part of the product's own operation, which — while not the "primary
     storage engine" the engineering standards (`PRODUCT_SPEC.md`/project
     brief rule #4) target — sits uncomfortably close to that line and
     undercuts the project's own stated purpose of proving the engine is
     real by using it; would also mean two storage engines' operational
     characteristics (backup, monitoring, scaling) to manage in production
     instead of one.
2. **Veyra system database (chosen).**
   - Pros: dogfoods the engine for a real, continuously-used workload
     (strong signal of trust in correctness); one storage technology to
     operate; control-plane metadata (accounts, projects, instances) maps
     acceptably well onto documents (no complex joins needed — most
     control-plane queries are lookups by ID or by owning org/project,
     which indexing already covers).
   - Cons: **bootstrapping circularity** — the service that provisions
     Veyra databases depends on a Veyra database existing and working
     correctly; a bug in the engine could take down the control plane
     itself, not just a tenant's data. Mitigated by explicitly **not**
     provisioning the system database through the self-service
     provisioning path (`CLOUD_PLATFORM_DESIGN.md` §1.1): it is
     operator-provisioned, directly monitored, and on its own dedicated
     backup schedule, so it is held to a higher operational bar than a
     typical tenant instance, not treated as "just another provisioned
     database."

## Consequences

- Control-plane development cannot begin (M14) until the engine is through
  the full MVP milestone set (M0–M13 in `IMPLEMENTATION_ROADMAP.md`),
  reinforcing — rather than conflicting with — the project's instruction
  not to skip ahead to cloud features before the engine works, since the
  control plane now structurally depends on a working, trusted engine.
- A control-plane-specific bug class exists that wouldn't exist with an
  external RDBMS: an engine-level bug affecting the system database could
  have outsized blast radius (control plane down, not just one tenant
  affected). This is accepted as a deliberate, disclosed risk (tracked in
  `IMPLEMENTATION_ROADMAP.md` §4), mitigated by the operational isolation
  described above, not eliminated.
- Relational-style queries the control plane might have wanted (e.g.
  complex billing joins) must be modeled as document queries/aggregation
  pipelines or application-level composition instead — acceptable given
  the control plane's actual query patterns are simple lookups, not
  analytical joins.

## Revisit Criteria

Revisit toward an external RDBMS only if the system database's
bootstrapping circularity causes a real incident (control-plane outage
caused by an engine bug) that an external RDBMS would have avoided, and
only after confirming the engine bug class involved isn't one that would
also need fixing for tenant correctness anyway (in which case switching
databases would not have prevented recurrence).

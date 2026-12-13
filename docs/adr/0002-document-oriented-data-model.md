# ADR-0002: Document-Oriented Data Model (Not Relational)

Status: Accepted
Date: Stage A planning

## Context

Veyra needs a data model for application data: relational (tables, fixed
schema, foreign keys, joins) or document-oriented (JSON-like, per-document
flexible structure, embedding over joins).

## Decision

Document-oriented, per `PRODUCT_SPEC.md` §4.1 and §5.1: JSON-like documents
(objects, arrays, scalars, nested structures), no enforced schema beyond
optional application-level/index-implied constraints, no relational joins in
the query engine.

## Alternatives Considered

1. **Relational with SQL.**
   - Pros: mature query semantics, joins, well-understood normalization.
   - Cons: requires a relational query planner/optimizer (joins, multi-table
     cost-based optimization) that is substantially more complex to build
     correctly from scratch than the document query engine in
     `QUERY_ENGINE_DESIGN.md`; SQL compatibility is explicitly out of scope
     per `PRODUCT_SPEC.md` §11; a schema migration system would be needed
     for a fixed-schema model, adding scope not requested.
2. **Key-value only (no structured query/index support beyond the key).**
   - Pros: simplest possible engine.
   - Cons: fails the functional requirements for filtering, sorting, and
     secondary indexing on arbitrary fields (`PRODUCT_SPEC.md` §5.2–§5.3);
     would push all query logic into application code, contrary to the
     product's purpose.

## Consequences

- No join support: multi-collection relationships are handled by embedding
  or application-side multiple queries (a `$lookup`-style aggregation stage
  is noted as future work in `INDEXING_AND_AGGREGATION.md` §9.2 but not
  MVP).
- Dynamic typing per document means index key encoding must handle
  mixed/missing types deterministically (`INDEXING_AND_AGGREGATION.md`
  §1.5) rather than relying on a fixed column type.
- Query validation (`QUERY_ENGINE_DESIGN.md` §3) is the main guard against
  malformed queries, in place of a schema-enforced type system.
- The document model must be versioned (`PRODUCT_SPEC.md` §4.1,
  `STORAGE_ENGINE_DESIGN.md` §10) since there is no external schema
  migration tool to lean on for format evolution.

## Revisit Criteria

Not expected to be revisited for this project's scope; a relational mode
would be a different product, not an evolution of this one.

# ADR 0001 — MongoDB with JSON-schema validation

**Status:** accepted · 2026-11-27

## Context

Business data varies by shop. A hardware store tracks `gstin`, `pack_size`, and per-item units; a
small kirana tracks none of them. In PostgreSQL, every variation is a migration or a nullable
column, and the onboarding form has to know the full schema before the first row exists — which is
exactly the "there is no foundation for him" problem.

## Decision

MongoDB as the primary store, with:

- one document per entity, scoped by `business_id`;
- a `$jsonSchema` validator on **every** collection;
- a repository layer that refuses any query without a `business_id`;
- a single-node replica set in Compose, so multi-document transactions are available.

## Consequences

**Positive.** Adding an optional field requires no migration. A customer with only a name is a
valid document. Onboarding can create a partial business and fill it in over several turns.

**Negative.** No joins — so invoices embed a `customer_snapshot`, and totals are denormalised on
purpose. Transactions require a replica set, which is an extra init container that must complete
before the API starts. Constraints are weaker than SQL, so validation discipline is a code
requirement, not a database guarantee.

**Honest alternative.** PostgreSQL with `JSONB` columns would have given most of the flexibility
*and* real foreign keys. We chose Mongo for document ergonomics and a simpler Compose story, not
because JSONB can't work. If cross-entity reporting becomes the dominant workload, this decision is
worth revisiting — and it is the one architectural choice here with a genuinely viable rival.

## Alternatives rejected

- **PostgreSQL + JSONB** — viable; see above.
- **Pure schemaless Mongo** — rejected: without validators, the data rots within weeks and every
  read path becomes defensive.
- **SQLite per tenant** — attractive for portability, but breaks the "one Compose stack" model and
  makes cross-tenant operations (support, analytics) painful.

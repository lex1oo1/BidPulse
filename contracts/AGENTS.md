# `contracts/` — Agent Governance & Contract-First Rules

## Purpose
`contracts/` is the **single source of truth** for all inter-service communication in BidPulse. Services share types ONLY through definitions and generated artifacts in this directory.

## Layout
- `proto/bidpulse/v1/` — Canonical `proto3` gRPC service and internal event definitions (`common.proto`, `auction.proto`, `events.proto`).
- `schemas/ws/v1/` — Versioned JSON Schema Draft 2020-12 definitions for all Phoenix WebSocket channel payloads (`envelope.schema.json`, `client-*.schema.json`, `server-*.schema.json`).
- `openapi/v1/api.yaml` — Canonical OpenAPI 3.1.0 REST specification for `core-go` and `apps/web` BFF endpoints.
- `gen/go/` & `gen/elixir/` — Generated code outputs produced by `buf generate` (never hand-edit generated files).
- `buf.yaml` & `buf.gen.yaml` — Buf v2 lint, breaking-change, and codegen configuration.

## Strict Rules
1. **Contract-First Only:** Update `.proto`, `.schema.json`, or `api.yaml` before changing any producer or consumer implementation.
2. **Versioning Policy:**
   - Within `v1`, all changes MUST be backward-compatible (additive optional fields only; never reuse or renumber protobuf field tags; never tighten existing schema constraints).
   - Any breaking change requires introducing `v2` (`proto/bidpulse/v2/`, `schemas/ws/v2/`, `openapi/v2/`).
3. **Money & Time Representation:**
   - Represent monetary values strictly as `int64` minor units (`*_cents`) alongside an ISO-4217 3-letter `currency` string. Floating-point types (`float`, `double`, `number` for currency) are forbidden.
   - Protobuf timestamps use `google.protobuf.Timestamp`; JSON/WebSocket timestamps use RFC 3339 / ISO-8601 `date-time` strings in UTC (`Z`).
4. **Strict JSON Schema Discipline:**
   - Every WebSocket schema MUST declare `"$schema": "https://json-schema.org/draft/2020-12/schema"`, a unique `"$id"`, `"additionalProperties": false`, and explicit `"required"` arrays.
   - Enumerated reasons and statuses MUST match `common.proto` and PostgreSQL `CHECK` constraints identically.
5. **OpenAPI Synchronization:** Any new HTTP endpoint, query parameter, cookie/CSRF requirement, or error envelope MUST be documented in `openapi/v1/api.yaml`.

## Local Verification Commands
- `buf lint` (from `contracts/`) — Validate Protobuf style and package rules.
- `buf breaking --against '.git#branch=develop,subdir=contracts'` — Ensure backward compatibility against `develop`.
- `buf generate` — Regenerate Go stubs into `gen/go/` (Elixir `gen/elixir/` bindings are generated via local `protoc-gen-elixir` in Level 3).
- `make contracts-lint` (from repo root) — Validate Protobuf, JSON Schemas, and OpenAPI syntax.

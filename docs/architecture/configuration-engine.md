# Configuration Engine

The configuration engine (PRD 8) is the metronome of the platform: every
configurable concern -- hierarchy schemas, workflows, task types, entity
types, board types, automations, policies, naming, templates, views -- is a
configuration definition with versioned, validated documents.

Code: `internal/application/configuration`, `internal/domain/configuration`.

## Domains

`hierarchy_schema | entity_type | board_type | workflow | task_type |
automation | policy | naming | template | view`

Definitions are keyed per domain (`domain + key` identifies a definition in a
tenant) and optionally scoped to a workspace (`scope_type: tenant|workspace`,
`workspace_id`). A definition may declare a `parent_id`/`parent_key` for
inheritance.

## Definitions, versions, immutability

- `configuration_definitions`: identity, domain, key, parent linkage, latest
  version pointer, status.
- `configuration_versions`: append-only; each has `version` (int, per
  definition), `status` (`draft` -> `published`), `document` (JSONB),
  `change_summary`, audit fields (`created_by`, `published_by`,
  `published_at`).
- A **published version never mutates**. Editing means `PUT
  /configurations/{id}/draft` which creates the next draft version
  (superseding any prior unpublished draft); publishing freezes it and
  bumps `latest_version`.
- Workflow documents additionally snapshot into `workflow_definitions` at
  publish time so the task engine resolves a published workflow by
  `(key, version)` without touching the configuration tables.

## Inheritance and effective resolution

A child definition declares a parent (`parent_key` at creation).
`GET /configurations/{id}/effective` walks the chain from root to the
definition and merges documents bottom-up:

- **Objects merge by top-level key** (recursive for nested objects).
- **Arrays whose elements carry a `"key"` field merge by key**: a child
  element with the same key overrides/extends the parent element; new keys
  are added; other arrays and scalars replace wholesale.
- Cycles are rejected during resolution; the response also returns the
  resolved chain (e.g. `workflow/base@v2 -> workflow/software_dev@v3`) for
  explainability.

This is how a tenant defines one base workflow and a team-level override
adds a state without redefining the rest.

Implementation: `mergeJSON`/`mergeValue` in
`internal/application/configuration/service.go`.

## Validators

Each domain can register a validator (`RegisterValidator`). Validators
return `[]dconfig.Issue{Path, Code, Message}` with precise JSON paths, e.g.:

```
$.node_types[2].key          duplicate      node type key "team" is duplicated
$.relationships[0].child     unknown_reference  parent type "org" is not defined
$.transitions[3].guards[0]   invalid        unknown guard type "shell_exec"
```

The hierarchy validator (`application/hierarchy`) checks stable keys,
duplicate node type keys, known relationship references, no self-reference,
and that board node types are not containers. `GET
/configurations/{id}/validate` runs the registered validator plus generic
JSON checks and is also enforced inside `Publish` -- an invalid document
cannot be published (error class `configuration_invalid`).

## Publication hooks and materialization

`RegisterHook(domain, hook)` lets engine packages subscribe to publication
(`PRD 8.2`). At publish time, hooks materialize the published document into
the engine's runtime tables: hierarchy schemas -> `hierarchy_node_types` +
`hierarchy_relationship_rules`; workflows -> `workflow_definitions`;
task types -> `task_type_definitions`. `wireConfigurationEngine` in
`cmd/server/wire.go` registers them. Materialization is idempotent by key, and
runs in the transaction that publishes the version: when it fails, the version
stays a draft and can be published again.

## Import / export / diff

- `GET /configurations/export?domain=...` produces a portable
  `ImportDocument` with definitions ordered parent-first and parent links
  expressed by key (`parent_key`).
- `POST /configurations/import` re-creates definitions and their published
  versions in the target tenant, importing parents before children; existing
  keys are skipped (response reports `created`/`skipped`). An import that fails
  creates nothing.
- `GET /configurations/{id}/diff?from=&to=` returns field-level
  `DiffEntry`s between two versions (add/remove/change), powering audit and
  UI diffs.

## REST surface

```
GET|POST /api/v1/configurations?domain=&workspace_id=
GET      /api/v1/configurations/{id}
PUT      /api/v1/configurations/{id}/draft      {document, change_summary}
POST     /api/v1/configurations/{id}/publish    {change_summary}
GET      /api/v1/configurations/{id}/versions
GET      /api/v1/configurations/{id}/versions/{version}
GET      /api/v1/configurations/{id}/effective
GET      /api/v1/configurations/{id}/validate
GET      /api/v1/configurations/{id}/diff?from=&to=
POST     /api/v1/configurations/import
GET      /api/v1/configurations/export?domain=
```

Authorization: configuration mutations require the `configure` action; reads
respect tenant scope.

## Design notes

- Documents are stored as JSONB with GIN indexing where filters need it
  ([database](../development/database.md)).
- There is no schema registry service or migration of documents needed by
  tenants: schema evolution is handled by publishing new versions and, where
  structures change, new definitions -- see
  [hierarchy engine](hierarchy-engine.md) for the concrete evolution path.
- Nothing in a document is ever executed; validators and hooks are compiled
  Go registered per domain (anti-pattern 34.8).

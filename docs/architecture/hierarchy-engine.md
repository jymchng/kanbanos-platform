# Hierarchy Engine

The hierarchy engine (PRD 9) stores arbitrary organizational trees per
workspace: Federation > Organization > Department > Team > Project > Board
in `acme`, Program > Laboratory > Experiment > Dataset > Analysis >
Workboard in `helix` -- with no special-casing anywhere in the code.

Code: `internal/application/hierarchy`, `internal/domain/hierarchy`,
`internal/infrastructure/postgres/hierarchy_repo.go`.

## Schema documents

A `hierarchy_schema` configuration document defines:

```json
{
  "name": "Engineering Organization",
  "node_types": [
    {"key": "federation", "label": "Federation", "label_plural": "Federations",
     "is_container": true, "is_board": false, "metadata_schema": {...}},
    ...
    {"key": "board", "label": "Board", "is_container": false, "is_board": true}
  ],
  "relationships": [
    {"parent": "federation", "child": "organization", "required": true, "ordered": false},
    ...
  ]
}
```

- Node types carry labels, icon/color, `is_container`/`is_board` flags,
  sort order, and an optional `metadata_schema` (JSON schema-ish map used
  for node metadata validation).
- Relationship rules constrain which parent types may have which child
  types, whether children are required, and whether ordering matters.
- Publication materializes types and rules into `hierarchy_node_types` and
  `hierarchy_relationship_rules` for fast lookups.

## Generic nodes

`hierarchy_nodes` is one table for every node of every type:

```
id, tenant_id, workspace_id, schema_id, node_type_key, parent_id, name,
description, metadata (jsonb), path, depth, position, created_by,
created_at, updated_at, archived_at
```

Node semantics (e.g. "a Team may contain Projects") live entirely in the
schema, so adding a node type is configuration, not a migration.

## Materialized path approach

Each node stores `path` = `/rootId/.../parentId/<ownId>/` and `depth`.
Why this design over the alternatives:

| Approach | Subtree query | Ancestors | Move cost | Notes |
|----------|--------------|-----------|-----------|-------|
| Adjacency only (parent_id) | recursive CTE per query | recursive CTE | cheap | slow, complex SQL everywhere |
| Closure table | tiny (join) | tiny | huge (rewrite N^2 rows) | extra table, more write amplification |
| **Materialized path** | `path LIKE '/prefix/%'` (btree index) | parse own path | rewrite subtree paths once | chosen here |

Trade-offs accepted:

- Path strings are bounded in practice by organizational depth (tens, not
  thousands of levels); path rewrite on move is one indexed UPDATE.
- Subtree/ancestor queries are single-index-range operations, which matches
  the platform's dominant access pattern (scoped membership resolution,
  board rollups, search).
- Node IDs are opaque strings embedded in paths; reparenting must rewrite
  prefixes atomically (below).

## Workspace of a node

A node is in the same workspace as its parent, because paths, inherited roles
and board lists follow the parent. `POST /hierarchy-nodes` takes the parent's
workspace when the request names none and answers 400 when it names another;
moving a node under a parent in another workspace is refused too. Permission is
checked on the parent, not on the workspace that the request names. Restoring a
node changes neither its parent nor its workspace. MCP only reads nodes.

Nodes stored by earlier versions are left alone. This read-only query lists
those that are in another workspace than their parent:

```
psql "$DATABASE_URL" -f scripts/misplaced-nodes.sql
```

## Reparenting algorithm (`POST /hierarchy-nodes/{id}/move`)

`Service.MoveNode` (PRD 9.7):

Everything below runs in **one transaction** that holds the tenant's hierarchy
lock (`InTreeTx`, a transaction-scoped advisory lock). Creating a node takes the
same lock, so a new child is never stored below an outdated path.

1. Load the node; reject moves of archived nodes.
2. Resolve the new parent (or root), which must be active and in the same
   workspace; the caller needs `move` on both. **Cycle prevention**: the moving
   node's id must not be a segment of the new parent's path, i.e. a node can
   never move under its own descendant. Because this is checked under the lock,
   two moves at the same time cannot form a loop either. Root moves check the
   node type is allowed at root level per the schema.
3. Compute `newPath = newParent.Path + nodeID + "/"` and the depth delta.
4. `MoveSubtree` updates the moved row (parent_id, path, depth) and rewrites
   every descendant row, archived ones included, with
   `path = newPath || suffix(oldPath)` and `depth += delta`. It finds them with
   the path-prefix index, or a table scan when the subtree is a large part of
   the table.
5. The node takes the requested `position`, or the place after its last sibling.
   With the same parent, a `position` only reorders; without one nothing changes
   (`moved_node_ids: 0`).
6. `hierarchy.node.moved` is published in the same transaction, with the old and
   the new parent. The hierarchy page and open boards refresh on it.
7. The result carries the new path and depth; the REST handler records an audit
   event.

Roles held on a node, and boards a node owns, are resolved from these paths on
every request, so permissions follow a move at once.

## Traversal operations

- `children` (parent_id, ordered by position), `ancestors` (split own path,
  root-to-parent), `descendants` (path prefix, without the node itself),
  `search` (name contains the text, `%` and `_` literally, within a workspace).
- Cross-node typed relationships live in `hierarchy_node_relationships`
  (`from_node_id, to_node_id, rel_type, metadata`) -- independent of the
  tree edges, so e.g. a Dataset can "reference" an Experiment from another
  branch without moving anything.

## Schema evolution

- Evolution is versioned configuration: publish a new schema version with
  added/renamed node types or new relationship rules.
- Existing nodes keep their `node_type_key`; renamed labels apply
  immediately (labels are read from node types at query time). Removing a
  node type requires no live nodes of that type (validators and the move
  checks enforce legality of new writes, not historical rows).
- A workspace binds to one schema (`nodes.schema_id`); migrating a workspace
  to a new schema is an explicit operation, not implicit.

## REST surface

```
GET   /api/v1/hierarchy-schemas/{schemaID}/node-types
GET   /api/v1/hierarchy-schemas/{schemaID}/rules
GET   /api/v1/hierarchy/search?workspace_id=&q=
POST  /api/v1/hierarchy-nodes                        {workspace_id, schema_id, node_type_key, parent_id, name, ...}
GET|PUT|DELETE /api/v1/hierarchy-nodes/{id}          (DELETE = archive)
POST  /api/v1/hierarchy-nodes/{id}/move              {new_parent_id, position}
POST  /api/v1/hierarchy-nodes/{id}/restore
GET   /api/v1/hierarchy-nodes/{id}/children|ancestors|descendants|relationships
POST  /api/v1/hierarchy-node-relationships           {from_node_id, to_node_id, rel_type, metadata}
```

Authorization uses node-scoped memberships: membership rows of
`resource_type = hierarchy_node` grant roles over the node's subtree
(resolved via path prefixes in the policy engine -- see
[policy engine](policy-engine.md)).

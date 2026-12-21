# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

[inferred from the repository] Teams running multi-tenant work operations in a self-hosted KanbanOS deployment: members who scan boards and move cards day to day, board and hierarchy administrators who configure the organization's structure, workflows, entities and terminology, and agent operators who register and supervise AI agent identities. Secondary audience: developers evaluating or extending the open-source platform.

## Product Purpose

[inferred from README and code] KanbanOS is a fully configurable, AI-agent-first work orchestration platform. The web app is the human console onto that configuration: browse the workspace hierarchy, work boards and task lists, open cards in a drawer, and administer hierarchy, workflows, entities, boards, agents and automations. Success means a person can find the work that matters, move it, and change the system's shape without touching code.

## Positioning

[inferred] Everything a product team usually hardcodes -- hierarchy, task types, workflow states, board columns, entity schemas, terminology -- is tenant configuration interpreted at runtime, with agents as first-class participants alongside people.

## Operating Context

[inferred] A browser, usually a desktop at work, inside a tenant deployment reachable on an internal host; also laptops and phones during the day. Users arrive from a notification or a link, scan a board, open a card, edit fields, comment, and move on. Admins spend longer editing configuration tables and designers. Terminology is tenant-specific: what one deployment calls Task/Board/Project another calls Experiment/Workboard/Program, so labels must always come from the terminology layer.

## Capabilities and Constraints

[inferred from code] React 18 + TypeScript + Vite + Tailwind single-page app; react-router routes under `/workspaces/:workspaceId`; TanStack Query for data; WebSocket for notifications; REST API at `@/lib/api`; token and identity in the client session. Existing UI kit in `src/components/ui` (Badge, Button, Card, Dialog, Drawer, EmptyState, Input, Select, Spinner, Table, Tabs, Textarea). Dark interface. Must preserve behavior, routes, data flows, terminology, and accessibility semantics. Responsive layout is required; the mobile shell and the notification popover currently overflow small viewports.

## Brand Commitments

[inferred] Name KanbanOS; the product is a serious operations tool, not a consumer toy. No marketing claims may be invented in the app. Existing terminology system is authoritative.

## Evidence on Hand

Real seeded demo tenants (`acme`, `helix`), live API and PostgreSQL data, extensive docs in `/docs`. No testimonials, pricing, or marketing copy exists and none should be fabricated.

## Product Principles

- Configuration is the product: structure, naming and workflow are data, so the interface must make tenant-configured shape legible.
- Work first: the board, the card and the task list are the center; administration is powerful but secondary.
- Agents are participants, not gadgets: agent identities, runs and costs deserve the same clarity as human work.
- Dense information, calm surface: many entities, states and fields without noise.
- Self-hosted trust: no dark patterns, no invented claims, explicit states for loading, empty and error.

## Accessibility & Inclusion

[inferred] Keyboard reachability, visible focus, labeled controls, sufficient contrast. No established standard is recorded in the repository.

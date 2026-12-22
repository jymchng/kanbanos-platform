// Curated board templates. They are ordinary export documents, so the
// gallery previews them through the same POST /boards/import dry run that a
// real import uses and can hand any of them straight to the conflict flow.

import type { BoardExportDocument } from "@/lib/api";

export interface BoardTemplate {
  id: string;
  name: string;
  /** Free-form group shown as a filter; templates may share a category. */
  category: string;
  description: string;
  document: BoardExportDocument;
}

const column = (key: string, label: string, stateKeys: string[], position: number, color: string) => ({
  key,
  label,
  state_keys: stateKeys,
  position,
  color,
});

const filterPreset = (filters: Record<string, unknown>) => ({
  name: "",
  view_type: "kanban",
  sharing: "private",
  config: { version: 1, filters },
});

export const BUILT_IN_BOARD_TEMPLATES: BoardTemplate[] = [
  {
    id: "software-delivery",
    name: "Software delivery",
    category: "Engineering",
    description: "A full delivery flow from backlog to done, with review and testing columns.",
    document: {
      format: "kanbanos.board",
      format_version: 2,
      board: {
        key: "software_delivery",
        name: "Software delivery",
        description: "Backlog → Ready → Implementation → Review → Testing → Done.",
        type_key: "kanban",
        workflow_key: "software_dev",
        task_types: ["task", "bug", "feature"],
        columns: [
          column("backlog", "Backlog", ["backlog"], 0, "#94a3b8"),
          column("ready", "Ready", ["ready"], 1, "#0ea5e9"),
          column("implementation", "Implementation", ["implementation"], 2, "#f59e0b"),
          column("review", "Review", ["review"], 3, "#8b5cf6"),
          column("testing", "Testing", ["testing"], 4, "#06b6d4"),
          column("done", "Done", ["completed"], 5, "#22c55e"),
        ],
        swimlanes: { mode: "none" },
        wip: { behavior: "warn", notify: false },
        default_view: "kanban",
        allowed_views: ["kanban", "list", "table", "calendar"],
      },
      saved_views: [
        { ...filterPreset({ priorities: ["critical", "high"] }), name: "High priority" },
        { ...filterPreset({ assigneeIds: ["__unassigned__"] }), name: "Unassigned" },
      ],
    },
  },
  {
    id: "bug-triage",
    name: "Bug triage",
    category: "Quality",
    description: "An intake board for defects: triage, investigate, fix, verify.",
    document: {
      format: "kanbanos.board",
      format_version: 2,
      board: {
        key: "bug_triage",
        name: "Bug triage",
        description: "Inbox → Investigating → Fixing → Verifying → Done.",
        type_key: "kanban",
        workflow_key: "software_dev",
        task_types: ["bug"],
        columns: [
          column("inbox", "Inbox", ["backlog"], 0, "#94a3b8"),
          column("investigating", "Investigating", ["ready"], 1, "#0ea5e9"),
          column("fixing", "Fixing", ["implementation"], 2, "#f59e0b"),
          column("verifying", "Verifying", ["testing"], 3, "#06b6d4"),
          column("done", "Done", ["completed"], 4, "#22c55e"),
        ],
        swimlanes: { mode: "priority" },
        wip: { behavior: "warn", notify: true },
        default_view: "kanban",
        allowed_views: ["kanban", "list"],
      },
      saved_views: [
        { ...filterPreset({ typeKeys: ["bug"], priorities: ["critical"] }), name: "Critical bugs" },
        { ...filterPreset({ typeKeys: ["bug"], assigneeIds: ["__unassigned__"] }), name: "Needs an owner" },
      ],
    },
  },
  {
    id: "support-queue",
    name: "Support queue",
    category: "Support",
    description: "A lightweight queue for incoming requests, with an unassigned preset.",
    document: {
      format: "kanbanos.board",
      format_version: 2,
      board: {
        key: "support_queue",
        name: "Support queue",
        description: "New requests, active work and a completed lane.",
        type_key: "kanban",
        workflow_key: "software_dev",
        task_types: ["task"],
        columns: [
          column("incoming", "Incoming", ["backlog"], 0, "#94a3b8"),
          column("active", "Active", ["implementation"], 1, "#f59e0b"),
          column("done", "Done", ["completed"], 2, "#22c55e"),
        ],
        swimlanes: { mode: "none" },
        wip: { behavior: "warn", notify: false },
        default_view: "list",
        allowed_views: ["list", "kanban"],
      },
      saved_views: [
        { ...filterPreset({ assigneeIds: ["__unassigned__"] }), name: "Unassigned requests" },
        { ...filterPreset({ priorities: ["critical", "high"] }), name: "Escalated" },
      ],
    },
  },
];

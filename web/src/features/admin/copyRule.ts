/** Copies an automation rule, also for other boards. */
import type { AutomationDef, BoardDefinition, CardTemplate, WorkflowDefinition } from "@/lib/api";
import { freeKey, type RuleDraft } from "./readyMadeRules";

type Kind = "board" | "state" | "column" | "move" | "type" | "template";
/** Gets each thing that depends on a board, and that board; returns what to put there, or "" to leave it out. */
type Visit = (kind: Kind, value: string, board: string) => string;
type Config = Record<string, unknown>;

const FIELD_KINDS: Record<string, Kind> = {
  board_id: "board", state_key: "state", from_state: "state", to_state: "state", column_key: "column", transition_key: "move",
};

const configOf = (part: { config?: Config }): Config => part.config ?? {};

/** The board that the rule's trigger and conditions are about, or "". */
function watchedBoard(def: AutomationDef): string {
  const named = configOf(def.trigger).board_id ??
    def.conditions?.find((c) => c.type === "field" && c.field === "board_id" && c.op === "equals")?.value;
  return typeof named === "string" ? named : "";
}

function mapBoardThings(def: AutomationDef, visit: Visit) {
  const watched = watchedBoard(def);
  const one = (kind: Kind, value: unknown, board = watched): unknown => {
    if (Array.isArray(value)) return value.map((item) => one(kind, item, board));
    return typeof value === "string" && value !== "" ? visit(kind, value, board) : value;
  };
  const settings = (config: Config, kinds: Record<string, Kind>, board?: string): Config =>
    Object.fromEntries(Object.entries(config)
      .map(([key, value]) => [key, kinds[key] ? one(kinds[key], value, board) : value] as const)
      .filter(([key, value]) => !(kinds[key] && value === "")));
  type Condition = NonNullable<AutomationDef["conditions"]>[number];
  const condition = (c: Condition): Condition => {
    const kind = c.type === "state_in" ? "state" : c.type === "field" ? FIELD_KINDS[c.field ?? ""] : undefined;
    return {
      ...c,
      ...(kind ? { value: one(kind, c.value) } : {}),
      ...(c.children ? { children: c.children.map(condition) } : {}),
    } as Condition;
  };
  const policy = (def.execution_policy ?? {}) as Config;
  return {
    trigger: def.trigger.config
      ? { ...def.trigger, config: settings(def.trigger.config, { board_id: "board", state_keys: "state", column_key: "column" }) }
      : def.trigger,
    conditions: (def.conditions ?? []).map(condition),
    actions: def.actions.map((action) => {
      if (!action.config) return action;
      if (action.type === "change_status") return { ...action, config: settings(action.config, { transition_key: "move" }) };
      if (action.type !== "create_task") return action;
      const board = typeof action.config.board_id === "string" ? action.config.board_id : "";
      return { ...action, config: settings(action.config, { board_id: "board", type_key: "type", template_id: "template" }, board) };
    }),
    execution_policy: (Array.isArray(policy.alert_routing)
      ? { ...policy, alert_routing: policy.alert_routing.map((route: Config) => settings(route, { board_id: "board" })) }
      : policy) as AutomationDef["execution_policy"],
  };
}

/** The boards that the rule names. */
export function boardsOf(def: AutomationDef): string[] {
  const found = new Set<string>();
  mapBoardThings(def, (kind, value) => {
    if (kind === "board") found.add(value);
    return value;
  });
  return [...found];
}

/** Something in the rule that another board does not have. */
export interface Misfit {
  id: string;
  what: string;
  value: string;
  board: BoardDefinition;
  options: [string, string][];
}

export interface Surroundings {
  boards: BoardDefinition[];
  workflows: WorkflowDefinition[];
  templates: CardTemplate[];
}

/** Stands for leaving the setting out. */
export const NONE = "-";

const misfitId = (kind: Kind, value: string, board: string) => `${kind}:${board}:${value}`;

/** What does not fit the boards in `target`, which maps the rule's boards to the copy's. */
export function misfits(def: AutomationDef, target: Record<string, string>, around: Surroundings): Misfit[] {
  const found = new Map<string, Misfit>();
  mapBoardThings(def, (kind, value, from) => {
    const board = around.boards.find((b) => b.id === target[from]);
    if (kind === "board" || !board || board.id === from) return value;
    const workflow = around.workflows.find((w) => w.key === board.workflow_key)?.document;
    const choices: Record<Exclude<Kind, "board">, { what: string; options: [string, string][]; fits?: boolean }> = {
      state: { what: "State", options: (workflow?.states ?? []).map((s) => [s.key, s.label]) },
      move: { what: "Move", options: (workflow?.transitions ?? []).map((t) => [t.key, t.label]) },
      column: {
        what: "Column",
        options: [
          [NONE, "All columns with a limit"],
          ...board.columns.filter((c) => c.wip_limit != null).map((c): [string, string] => [c.key, c.label]),
        ],
      },
      type: {
        what: "Card type",
        options: (board.task_types ?? []).map((type) => [type, type]),
        fits: !board.task_types?.length,
      },
      template: {
        what: "Template",
        options: [
          [NONE, "No template"],
          ...around.templates.filter((t) => t.active && t.workspace_id === board.workspace_id).map((t): [string, string] => [t.id, t.name]),
        ],
      },
    };
    const { what, options, fits } = choices[kind];
    if (!fits && !options.some(([key]) => key === value)) {
      const id = misfitId(kind, value, from);
      found.set(id, { id, what, value, board, options });
    }
    return value;
  });
  return [...found.values()];
}

/** Shortens to what the server accepts, which counts bytes. */
function shorten(text: string, bytes: number): string {
  const letters = [...text];
  while (new TextEncoder().encode(letters.join("")).length > bytes) letters.pop();
  return letters.join("");
}

export const copyName = (def: AutomationDef) => shorten(`Copy of ${def.name}`, 120);

/** The copy: switched off, for the boards in `target`, with `chosen` in place of what does not fit. */
export function copyDraft(
  def: AutomationDef,
  name: string,
  taken: string[],
  target: Record<string, string>,
  chosen: Record<string, string>,
  boards: BoardDefinition[],
): RuleDraft {
  const parts = mapBoardThings(def, (kind, value, from) => {
    if (kind === "board") return target[value] ?? value;
    const instead = chosen[misfitId(kind, value, from)] ?? value;
    return instead === NONE ? "" : instead;
  });
  // A rule that is limited to a workspace moves along with its board.
  const moved = boardsOf(def).filter((id) => target[id] && target[id] !== id);
  const workspace = boards.find((b) => b.id === target[moved[0]])?.workspace_id;
  return {
    key: freeKey(`${def.key.slice(0, 59)}_copy`, taken),
    name,
    description: def.description ?? "",
    enabled: false,
    ...(def.workspace_id ? { workspace_id: workspace ?? def.workspace_id } : {}),
    ...parts,
  };
}

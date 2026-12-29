/**
 * The two short ways to a new automation rule: from a ready-made one, and as a
 * copy. Both ask only for what is missing, and then save the rule or hand it to
 * the ordinary form.
 */
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useQueries, useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Button, Dialog, Input, Select, Spinner, Textarea } from "@/components/ui";
import {
  listBoards,
  listCardTemplates,
  listTags,
  listTaskTypes,
  listWorkflows,
  type AutomationDef,
  type BoardDefinition,
} from "@/lib/api";
import { errText } from "@/lib/errors";
import { browserTimeZone } from "@/lib/format";
import { NamedIdsField } from "./access/NamedIdsField";
import { useNames } from "./access/lookup";
import { boardsOf, copyDraft, copyName, misfits } from "./copyRule";
import { Labelled } from "./CreateTaskFields";
import {
  type Answers,
  type Ask,
  createRule,
  describe,
  freeKey,
  READY_MADE_RULES,
  readyMadeDraft,
  type ReadyMadeRule,
  type RuleDraft,
} from "./readyMadeRules";

interface StartProps {
  /** The keys that rules have already. */
  takenKeys: string[];
  onClose: () => void;
  onSaved: (message: string, id?: string) => void | Promise<void>;
  /** Opens the ordinary form, filled with the draft or empty. */
  onForm: (draft: RuleDraft | null) => void;
}

const useBoards = (enabled = true) =>
  useQuery({ queryKey: ["automation-boards"], queryFn: ({ signal }) => listBoards(undefined, signal), enabled });
const useWorkflows = (enabled = true) =>
  useQuery({ queryKey: ["automation-workflows"], queryFn: ({ signal }) => listWorkflows(signal), enabled });

/** Shows its children once all choices are there. */
function Loaded(props: {
  queries: { isLoading: boolean; error: Error | null; refetch: () => unknown }[];
  children: ReactNode;
}) {
  const failed = props.queries.filter((query) => query.error);
  if (failed.length > 0) {
    return (
      <div role="alert" className="space-y-2 text-sm text-red-300">
        <p>Could not load the choices: {errText(failed[0].error)}</p>
        <Button size="sm" variant="secondary" onClick={() => failed.forEach((query) => void query.refetch())}>Try again</Button>
      </div>
    );
  }
  if (props.queries.some((query) => query.isLoading)) {
    return <div role="status" className="flex items-center gap-2 text-sm text-slate-400"><Spinner label="" /> Loading…</div>;
  }
  return props.children;
}

/** The end of both dialogs: checks, saves, and offers the ordinary form. */
function DraftForm(props: {
  /** What still has to be filled in, by the `data-ask` of its field. */
  missing: { ask: string; what: string }[];
  /** Why the rule cannot work here, whatever is filled in. */
  blocked?: boolean;
  draft: () => RuleDraft;
  submitLabel: string;
  back: ReactNode;
  onSaved: StartProps["onSaved"];
  onForm: StartProps["onForm"];
  children: ReactNode;
}) {
  const form = useRef<HTMLFormElement>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // The fields come after the dialog, once the choices are loaded.
  useEffect(() => form.current?.querySelector<HTMLElement>("[data-ask] :is(input, select, textarea)")?.focus(), []);

  const complete = () => {
    if (props.missing.length === 0) return true;
    setError(`Still missing: ${props.missing.map((item) => item.what).join(", ")}.`);
    form.current?.querySelector<HTMLElement>(`[data-ask="${props.missing[0].ask}"] :is(input, select, textarea)`)?.focus();
    return false;
  };
  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || props.blocked || !complete()) return;
    setBusy(true);
    setError(null);
    try {
      const draft = props.draft();
      const id = await createRule(draft);
      await props.onSaved(`Rule "${draft.name}" ${draft.enabled ? "created and enabled" : "created. It is switched off"}.`, id);
    } catch (e) {
      setError(errText(e));
      setBusy(false);
    }
  };

  return (
    <form ref={form} noValidate onSubmit={(event) => void save(event)} className="space-y-4">
      {props.children}
      <p className="text-xs text-slate-400">The rule runs with the rights of whoever saved it last.</p>
      {error ? (
        <p role="alert" className="break-words rounded border border-red-800 bg-red-950/60 px-3 py-2 text-sm text-red-200">{error}</p>
      ) : null}
      <div className="flex flex-wrap justify-end gap-2">
        {props.back}
        <Button variant="secondary" disabled={busy || props.blocked} onClick={() => { if (complete()) props.onForm(props.draft()); }}>
          Open in the full form
        </Button>
        <Button type="submit" variant="primary" disabled={busy || props.blocked}>{busy ? "Saving…" : props.submitLabel}</Button>
      </div>
    </form>
  );
}

// ---------------------------------------------------------------- ready-made

export function NewRuleDialog(props: StartProps) {
  const [rule, setRule] = useState<ReadyMadeRule | null>(null);
  if (rule) {
    return (
      <Dialog key={rule.id} open onClose={props.onClose} title={rule.name} widthClassName="max-w-lg">
        <Questions {...props} rule={rule} onBack={() => setRule(null)} />
      </Dialog>
    );
  }
  return (
    <Dialog key="choose" open onClose={props.onClose} title="New automation rule" widthClassName="max-w-lg">
      <p className="mb-3 text-sm text-slate-400">Choose what should happen. Nothing is saved before you say so.</p>
      <ul className="space-y-2">
        {READY_MADE_RULES.map((item) => (
          <li key={item.id}>
            <Button variant="secondary" className="w-full" onClick={() => setRule(item)}>
              {item.name}
            </Button>
          </li>
        ))}
      </ul>
      <Button variant="ghost" className="mt-3 w-full" onClick={() => props.onForm(null)}>Start from scratch</Button>
    </Dialog>
  );
}

const ASK_WORDS: Record<Ask, string> = {
  person: "person", board: "board", wip_board: "board", days: "number of days", state: "state", type: "card type", new_type: "card type",
  title: "title of the card", tag: "tag", text: "text of the comment",
};

const quoted = (text?: string) => (text?.trim() ? `“${text.trim()}”` : undefined);

function Questions(props: StartProps & { rule: ReadyMadeRule; onBack: () => void }) {
  const { rule } = props;
  const [name, setName] = useState(rule.name);
  const [answers, setAnswers] = useState<Answers>({ days: "3" });
  const asked = (ask: Ask) => rule.asks.some((item) => item.ask === ask);
  const answer = (ask: Ask) => (value: string) => setAnswers((all) => ({ ...all, [ask]: value }));

  const boards = useBoards(asked("board") || asked("wip_board"));
  const workflows = useWorkflows(asked("state"));
  const types = useQuery({
    queryKey: ["automation-task-types"], queryFn: ({ signal }) => listTaskTypes(signal), enabled: asked("type") || asked("new_type"),
  });
  const tags = useQuery({ queryKey: ["automation-tags"], queryFn: () => listTags(undefined, 200), enabled: asked("tag") });
  const people = useNames("person", answers.person ? [answers.person] : []);
  const zone = browserTimeZone();

  const openBoards = (boards.data ?? []).filter((board) => !board.archived_at);
  const board = openBoards.find((item) => item.id === (answers.board || answers.wip_board));
  // The same state can be in several workflows.
  const states = [...new Map(
    (workflows.data ?? []).flatMap((workflow) => workflow.document.states).map((state) => [state.key, state.label]),
  )];
  const allowed = board?.task_types ?? [];
  const cardTypes = (types.data ?? [])
    .filter((type) => type.active !== false && (allowed.length === 0 || allowed.includes(type.key)))
    // A rule that creates cards has no place for the values of required fields.
    .filter((type) => !asked("new_type") || !type.attribute_schema?.some((field) => field.required))
    .map((type): [string, string] => [type.key, type.name]);

  const days = Number(answers.days);
  const valid = (ask: Ask) =>
    ask === "days" ? Number.isInteger(days) && days >= 1 && days <= 365
      : ask === "type" || ask === "new_type" ? cardTypes.some(([key]) => key === answers[ask])
        : !!answers[ask]?.trim();
  const missing = [
    ...(name.trim() ? [] : [{ ask: "name", what: "name" }]),
    ...rule.asks.filter((item) => !item.optional && !valid(item.ask)).map(({ ask }) => ({
      ask, what: ask === "days" ? "number of days from 1 to 365" : ASK_WORDS[ask],
    })),
  ];
  const sentence = describe(rule, definedOnly({
    person: answers.person ? people.get(answers.person)?.name ?? "the chosen person" : undefined,
    board: board ? quoted(board.name) : rule.asks.some((item) => item.ask === "board" && item.optional) ? "any board" : undefined,
    wip_board: quoted(board?.name),
    days: valid("days") ? String(days) : undefined,
    state: quoted(states.find(([key]) => key === answers.state)?.[1]),
    type: quoted(cardTypes.find(([key]) => key === answers.type)?.[1]),
    new_type: quoted(cardTypes.find(([key]) => key === answers.new_type)?.[1]),
    title: quoted(answers.title),
    tag: quoted(tags.data?.find((tag) => tag.key === answers.tag)?.name),
    text: quoted(answers.text),
    zone,
  }));

  const field = (ask: Ask, optional: boolean) => {
    const set = answer(ask);
    const value = answers[ask] ?? "";
    switch (ask) {
      case "person":
        return <NamedIdsField single kind="person" label="Who?" value={value} onChange={set} />;
      case "board":
      case "wip_board":
        if (openBoards.length === 0 && !optional) return <Lacking text="There is no board yet." to="board-designer" link="Create one in the board designer" />;
        return (
          <>
            <Labelled label="Which board?">
              <Options value={value} empty={optional ? "Any board" : "Choose…"} options={openBoards.map((b) => [b.id, b.name])} onChange={set} />
            </Labelled>
            {ask === "wip_board" && board && !hasLimit(board) ? (
              <Lacking
                text={`No column of “${board.name}” has a WIP limit, so this rule would never run.`}
                to="board-designer" workspace={board.workspace_id} link="Set a limit in the board designer"
              />
            ) : null}
          </>
        );
      case "days":
        return (
          <Labelled label="After how many days?">
            <Input type="number" min={1} max={365} step={1} value={value} onChange={(e) => set(e.target.value)} />
          </Labelled>
        );
      case "state":
        if (states.length === 0) return <Lacking text="No workflow has states yet." to="workflow-designer" link="Add them in the workflow designer" />;
        return (
          <Labelled label="Which state?">
            <Options value={value} empty="Choose…" options={states} onChange={set} />
          </Labelled>
        );
      case "type":
      case "new_type":
        if (cardTypes.length === 0) return <Lacking text={ask === "type" ? "There is no card type yet." : "There is no card type without required fields."} to="entity-designer" link="Add one in the entity designer" />;
        return (
          <Labelled label="Which card type?">
            <Options value={valid(ask) ? value : ""} empty="Choose…" options={cardTypes} onChange={set} />
          </Labelled>
        );
      case "title":
        return <Labelled label="Title of the card"><Input maxLength={300} value={value} onChange={(e) => set(e.target.value)} /></Labelled>;
      case "tag":
        // Tags are set up through the API; there is no page to link to.
        if (!tags.data?.length) return <p role="status" className="text-sm text-amber-300">There is no tag yet. An administrator can add one through the API (POST /tags).</p>;
        return (
          <Labelled label="Which tag?">
            <Options value={value} empty="Choose…" options={tags.data.map((tag) => [tag.key, tag.name])} onChange={set} />
          </Labelled>
        );
      case "text":
        return <Labelled label="Text of the comment"><Textarea rows={3} maxLength={10000} value={value} onChange={(e) => set(e.target.value)} /></Labelled>;
    }
  };

  return (
    <Loaded queries={[boards, workflows, types, tags]}>
      <DraftForm
        missing={missing}
        blocked={asked("wip_board") && !!board && !hasLimit(board)}
        draft={() => readyMadeDraft(rule, answers, {
          name: name.trim(), key: freeKey(`rule_${rule.id}`, props.takenKeys), zone, description: sentence,
        })}
        submitLabel="Create rule"
        back={<Button variant="ghost" onClick={props.onBack}>Back</Button>}
        onSaved={props.onSaved}
        onForm={props.onForm}
      >
        <p aria-live="polite" className="break-words rounded border border-slate-800 bg-slate-950/60 px-3 py-2 text-sm text-slate-200">
          {sentence}
        </p>
        {rule.asks.map(({ ask, optional }) => <div key={ask} data-ask={ask}>{field(ask, optional)}</div>)}
        <div data-ask="name">
          <Labelled label="Name of the rule"><Input maxLength={120} value={name} onChange={(e) => setName(e.target.value)} /></Labelled>
        </div>
      </DraftForm>
    </Loaded>
  );
}

const hasLimit = (board: BoardDefinition) => board.columns.some((column) => column.wip_limit != null);

const definedOnly = (words: Record<string, string | undefined>) =>
  Object.fromEntries(Object.entries(words).filter((entry): entry is [string, string] => entry[1] !== undefined));

function Options(props: { value: string; empty: string; options: [string, string][]; onChange: (value: string) => void }) {
  return (
    <Select value={props.value} onChange={(e) => props.onChange(e.target.value)}>
      <option value="">{props.empty}</option>
      {props.options.map(([key, label]) => <option key={key} value={key}>{label}</option>)}
    </Select>
  );
}

/** Something that the rule needs is not there, and where to set it. */
function Lacking(props: { text: string; to: string; workspace?: string; link: string }) {
  return (
    <p role="status" className="mt-2 text-sm text-amber-300">
      {props.text}{" "}
      <Link className="underline underline-offset-2" to={props.workspace ? `/workspaces/${props.workspace}/${props.to}` : `../${props.to}`} relative="path">
        {props.link}
      </Link>
      .
    </p>
  );
}

// ---------------------------------------------------------------- copy

export function CopyRuleDialog(props: StartProps & { rule: AutomationDef }) {
  return (
    <Dialog open onClose={props.onClose} title="Copy automation rule" widthClassName="max-w-lg">
      <CopyQuestions {...props} />
    </Dialog>
  );
}

function CopyQuestions(props: StartProps & { rule: AutomationDef }) {
  const { rule } = props;
  const id = useId();
  const named = boardsOf(rule);
  const [name, setName] = useState(() => copyName(rule));
  const [target, setTarget] = useState<Record<string, string>>(() => Object.fromEntries(named.map((board) => [board, board])));
  const [chosen, setChosen] = useState<Record<string, string>>({});
  const boards = useBoards(named.length > 0);
  const workflows = useWorkflows(named.length > 0);
  const openBoards = (boards.data ?? []).filter((board) => !board.archived_at);
  const workspaces = [...new Set(openBoards
    .filter((board) => named.some((from) => target[from] === board.id && from !== board.id))
    .map((board) => board.workspace_id))];
  const usesTemplate = rule.actions.some((action) => action.type === "create_task" && action.config?.template_id);
  const templates = useQueries({
    queries: (usesTemplate ? workspaces : []).map((workspace) => ({
      queryKey: ["automation-card-templates", workspace],
      queryFn: ({ signal }: { signal: AbortSignal }) => listCardTemplates(workspace, signal),
    })),
  });
  const loading = templates.some((query) => query.isLoading);
  const failed = templates.find((query) => query.error);

  const unfit = misfits(rule, target, {
    boards: openBoards,
    workflows: workflows.data ?? [],
    templates: templates.flatMap((query) => query.data ?? []),
  });
  // A choice for one board means nothing for the next one.
  const chosenFor = (item: (typeof unfit)[number]) =>
    item.options.some(([key]) => key === chosen[item.id]) ? chosen[item.id] : "";
  const noLimit = rule.trigger.type === "wip_limit_exceeded"
    ? openBoards.find((board) => board.id === target[String(rule.trigger.config?.board_id)] && !hasLimit(board))
    : undefined;
  const missing = [
    ...(name.trim() ? [] : [{ ask: "name", what: "name" }]),
    ...named.filter((board) => !openBoards.some((open) => open.id === target[board])).map((board) => ({ ask: board, what: "board" })),
    ...(loading || failed ? [{ ask: "", what: "the templates of the other board" }] : []),
    ...unfit.filter((item) => !chosenFor(item)).map((item) => ({ ask: item.id, what: `${item.what.toLowerCase()} instead of “${item.value}”` })),
  ];

  return (
    <Loaded queries={[boards, workflows]}>
      <DraftForm
        missing={missing}
        draft={() => copyDraft(rule, name.trim(), props.takenKeys, target,
          Object.fromEntries(unfit.map((item) => [item.id, chosenFor(item)])), openBoards)}
        submitLabel="Create copy"
        back={<Button variant="ghost" onClick={props.onClose}>Cancel</Button>}
        onSaved={props.onSaved}
        onForm={props.onForm}
      >
        <p className="text-sm text-slate-300">The copy is switched off until you enable it. The original does not change.</p>
        <div data-ask="name">
          <Labelled label="Name of the copy"><Input maxLength={120} value={name} onChange={(e) => setName(e.target.value)} /></Labelled>
        </div>
        {named.length === 0 ? (
          <p className="text-sm text-slate-400">This rule names no board, and neither will its copy.</p>
        ) : named.map((from) => {
          const original = (boards.data ?? []).find((board) => board.id === from);
          return (
            <div key={from} data-ask={from}>
              <Labelled label={named.length === 1 ? "Board" : `Board instead of “${original?.name ?? "a deleted board"}”`}>
                <Options
                  value={openBoards.some((board) => board.id === target[from]) ? target[from] : ""}
                  empty="Choose…"
                  options={openBoards.map((board) => [board.id, board.name])}
                  onChange={(board) => setTarget((all) => ({ ...all, [from]: board }))}
                />
              </Labelled>
            </div>
          );
        })}
        {noLimit ? (
          <Lacking
            text={`No column of “${noLimit.name}” has a WIP limit, so the copy cannot be enabled yet.`}
            to="board-designer" workspace={noLimit.workspace_id} link="Set a limit in the board designer"
          />
        ) : null}
        {failed ? (
          <p role="alert" className="text-sm text-red-300">
            Could not load the templates: {errText(failed.error)}{" "}
            <button type="button" className="underline underline-offset-2" onClick={() => void failed.refetch()}>Try again</button>
          </p>
        ) : null}
        {unfit.length > 0 ? (
          <div role="group" aria-labelledby={`${id}-unfit`} className="space-y-3 rounded border border-amber-700 p-3">
            <p id={`${id}-unfit`} className="text-sm text-amber-300">These do not exist on the other board. Choose again:</p>
            {unfit.map((item) => (
              <div key={item.id} data-ask={item.id}>
                <Labelled label={`${item.what} instead of “${item.value}”`}>
                  <Options
                    value={chosenFor(item)}
                    empty={item.options.length > 0 ? "Choose…" : `“${item.board.name}” has none`}
                    options={item.options}
                    onChange={(value) => setChosen((all) => ({ ...all, [item.id]: value }))}
                  />
                </Labelled>
              </div>
            ))}
          </div>
        ) : null}
      </DraftForm>
    </Loaded>
  );
}

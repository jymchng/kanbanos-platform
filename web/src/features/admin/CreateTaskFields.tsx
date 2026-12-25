/**
 * The settings of a `create_task` action. Like the schedule, they read and write
 * the JSON text that the rule form keeps.
 */
import { useId, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { AssigneePicker } from "@/features/board/AssigneePicker";
import { Input, Select, Textarea } from "@/components/ui";
import { listBoards, listCardTemplates, listTags, listTaskTypes } from "@/lib/api";
import { readConfig } from "./ScheduleFields";

export interface CreateTaskConfig {
  board_id?: string;
  template_id?: string;
  type_key?: string;
  title?: string;
  description?: string;
  priority?: string;
  assignee_ids?: string[];
  tags?: string[];
}

const PRIORITIES = ["critical", "high", "medium", "low"];

export function CreateTaskFields(props: {
  value: string;
  onChange: (value: string) => void;
  /** Names the fieldset, such as "Action 1: new card". */
  label: string;
  describedBy?: string;
}) {
  const id = useId();
  const config = readConfig<CreateTaskConfig>(props.value);
  const [tagText, setTagText] = useState((config.tags ?? []).join(", "));
  const change = (changes: CreateTaskConfig) => {
    const next = Object.entries({ ...config, ...changes })
      .filter(([, value]) => value !== undefined && value !== "" && !(Array.isArray(value) && value.length === 0));
    props.onChange(JSON.stringify(Object.fromEntries(next)));
  };

  const boards = useQuery({ queryKey: ["automation-boards"], queryFn: ({ signal }) => listBoards(undefined, signal) });
  const types = useQuery({ queryKey: ["automation-task-types"], queryFn: ({ signal }) => listTaskTypes(signal) });
  const tags = useQuery({ queryKey: ["automation-tags"], queryFn: () => listTags() });
  const board = (boards.data ?? []).find((b) => b.id === config.board_id);
  const templates = useQuery({
    queryKey: ["automation-card-templates", board?.workspace_id],
    queryFn: ({ signal }) => listCardTemplates(board!.workspace_id, signal),
    enabled: !!board,
  });
  const assignees = config.assignee_ids ?? [];
  const failed = [boards, types, templates].find((query) => query.isError);

  return (
    <fieldset aria-describedby={props.describedBy} className="w-full min-w-0 rounded border border-slate-800 p-3">
      <legend className="px-1 text-xs text-slate-400">{props.label}</legend>
      {failed ? (
        <p role="alert" className="mb-2 text-xs text-red-300">Could not load the choices: {failed.error?.message}</p>
      ) : null}
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Labelled label="Title" wide>
          <Input value={config.title ?? ""} maxLength={300} required onChange={(e) => change({ title: e.target.value })} />
        </Labelled>
        <Labelled label="Board">
          <Choice
            value={config.board_id}
            options={(boards.data ?? []).map((b) => [b.id, b.name])}
            empty="Choose…"
            // Templates belong to the board's workspace.
            onChange={(board_id) => change({ board_id, template_id: undefined })}
          />
        </Labelled>
        <Labelled label="Template (optional)">
          <Choice
            value={config.template_id}
            options={(templates.data ?? []).filter((t) => t.active).map((t) => [t.id, t.name])}
            empty="None"
            onChange={(template_id) => change({ template_id })}
          />
        </Labelled>
        <Labelled label="Card type">
          <Choice
            value={config.type_key}
            options={(types.data ?? []).filter((t) => t.active !== false).map((t) => [t.key, t.name])}
            empty={config.template_id ? "From the template" : "Choose…"}
            onChange={(type_key) => change({ type_key })}
          />
        </Labelled>
        <Labelled label="Priority (optional)">
          <Choice
            value={config.priority}
            options={PRIORITIES.map((p) => [p, p])}
            empty={config.template_id ? "From the template" : "None"}
            onChange={(priority) => change({ priority })}
          />
        </Labelled>
        <Labelled label="Description (optional)" wide>
          <Textarea rows={2} value={config.description ?? ""} onChange={(e) => change({ description: e.target.value })} />
        </Labelled>
        <Labelled label="Tags (comma-separated keys, optional)" wide>
          <Input
            value={tagText}
            aria-describedby={tags.data?.length ? `${id}-tags` : undefined}
            onChange={(e) => {
              setTagText(e.target.value);
              change({ tags: e.target.value.split(",").map((tag) => tag.trim()).filter(Boolean) });
            }}
          />
          {tags.data?.length ? (
            <span id={`${id}-tags`} className="mt-1 block text-xs text-slate-400">
              Available: {tags.data.slice(0, 20).map((tag) => tag.key).join(", ")}{tags.data.length > 20 ? ", …" : ""}
            </span>
          ) : null}
        </Labelled>
        <div role="group" aria-labelledby={`${id}-assignees`} className="text-sm sm:col-span-2">
          <span id={`${id}-assignees`} className="block text-slate-300">
            Assignees (optional){assignees.length > 0 ? `: ${assignees.length} selected` : ""}
          </span>
          <AssigneePicker
            open
            type="human"
            selectedIds={assignees}
            onToggle={(person) => change({
              assignee_ids: assignees.includes(person) ? assignees.filter((a) => a !== person) : [...assignees, person],
            })}
          />
        </div>
      </div>
    </fieldset>
  );
}

export function Labelled(props: { label: string; wide?: boolean; children: React.ReactNode }) {
  return (
    <label className={"block text-sm" + (props.wide ? " sm:col-span-2" : "")}>
      <span className="mb-1 block text-slate-300">{props.label}</span>
      {props.children}
    </label>
  );
}

/** A select that keeps showing a stored value which is no longer offered. */
export function Choice(props: {
  value?: string;
  options: [string, string][];
  empty: string;
  onChange: (value: string | undefined) => void;
}) {
  const value = props.value ?? "";
  return (
    <Select value={value} onChange={(e) => props.onChange(e.target.value || undefined)}>
      <option value="">{props.empty}</option>
      {value && !props.options.some(([key]) => key === value) ? <option value={value}>{value}</option> : null}
      {props.options.map(([key, name]) => <option key={key} value={key}>{name}</option>)}
    </Select>
  );
}

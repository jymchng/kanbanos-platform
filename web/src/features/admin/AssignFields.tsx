/** Whom an `assign_user` action adds to the card: its reporter, a person or an agent. */
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { AssigneePicker } from "@/features/board/AssigneePicker";
import { Select } from "@/components/ui";
import { getIdentity } from "@/lib/api";
import { Labelled } from "./CreateTaskFields";
import { readConfig } from "./ScheduleFields";

const REPORTER = "reporter";

export function AssignFields(props: {
  value: string;
  onChange: (value: string) => void;
  /** Names the fieldset, such as "Action 1: assignee". */
  label: string;
  describedBy?: string;
}) {
  const chosen = readConfig<{ identity_id: string }>(props.value).identity_id ?? "";
  const [picking, setPicking] = useState(chosen !== REPORTER);
  const change = (identity_id: string) => props.onChange(identity_id ? JSON.stringify({ identity_id }) : "");
  const person = picking && chosen && chosen !== REPORTER ? chosen : "";
  const identity = useQuery({
    queryKey: ["automation-assignee", person],
    queryFn: ({ signal }) => getIdentity(person, signal),
    enabled: person !== "",
    retry: false,
  });

  return (
    <fieldset aria-describedby={props.describedBy} className="w-full min-w-0 rounded border border-slate-800 p-3">
      <legend className="px-1 text-xs text-slate-400">{props.label}</legend>
      <Labelled label="Assign">
        <Select
          value={picking ? "identity" : REPORTER}
          onChange={(e) => {
            setPicking(e.target.value !== REPORTER);
            change(e.target.value === REPORTER ? REPORTER : "");
          }}
        >
          <option value="identity">A person or agent</option>
          <option value={REPORTER}>The card&apos;s reporter</option>
        </Select>
      </Labelled>
      {picking ? (
        <div className="mt-3 text-sm">
          <p role="status" className="text-slate-300">
            {person ? `Selected: ${identity.data?.display_name || identity.data?.username || person}` : "Nobody selected yet"}
          </p>
          <AssigneePicker open selectedIds={person ? [person] : []} onToggle={(id) => change(id === person ? "" : id)} />
        </div>
      ) : null}
      <p className="mt-2 text-xs text-slate-400">
        Other assignees stay. Whoever last saved this rule needs the permission to assign the card.
      </p>
    </fieldset>
  );
}

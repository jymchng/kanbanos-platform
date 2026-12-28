import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Badge, Button, Card, Dialog, Spinner } from "@/components/ui";
import { getReading, setReading, type ReadingSetting } from "@/lib/api";
import { formatNumber } from "@/lib/format";
import { useLacksPermission } from "@/features/board/useLacksPermission";
import { NeedsPermission } from "../tenantPermission";

const SHOWN = 10;

/** Who is affected, in one or two sentences. `on` is the setting they are true for. */
export function consequences({ affected, sees_all, people }: ReadingSetting["preview"], on: boolean): string[] {
  const all = `${formatNumber(sees_all)} of ${formatNumber(people)} have a role with view on the whole tenant and see everything.`;
  if (affected.length === 0) return ["Nobody loses sight of anything.", all];
  const will = on ? "" : "will ";
  const nothing = affected.filter((p) => p.sees_nothing).length;
  const assigned = affected.filter((p) => p.assigned_cards > 0);
  const cards = assigned.reduce((sum, p) => sum + p.assigned_cards, 0);
  return [
    `${formatNumber(affected.length)} of ${formatNumber(people)} people and agents ${will}see less than everything.`,
    nothing > 0 ? `${formatNumber(nothing)} of them ${will}see nothing at all.` : "",
    assigned.length > 0
      ? `From ${formatNumber(assigned.length)} of them, cards ${on ? "are" : "will be"} hidden that are assigned to them (${formatNumber(cards)} in total).`
      : "",
    all,
  ].filter(Boolean);
}

/** The tenant setting that limits reading to roles, with what it hides from whom. */
export function ReadingCard({ tenantId }: { tenantId: string }) {
  const client = useQueryClient();
  const { lacks, loading: checking } = useLacksPermission("configure", "tenant", (m) => m.resource_type === "tenant");
  const setting = useQuery({
    queryKey: ["reading", tenantId],
    queryFn: ({ signal }) => getReading(tenantId, signal),
    enabled: !checking && !lacks,
  });
  const [asking, setAsking] = useState(false);
  const [message, setMessage] = useState<{ kind: "error" | "notice"; text: string } | null>(null);
  const messageBox = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (message) messageBox.current?.focus();
  }, [message]);

  const change = useMutation({
    mutationFn: (on: boolean) => setReading(tenantId, on),
    onSuccess: async (_, on) => {
      setAsking(false);
      await setting.refetch();
      void client.invalidateQueries({ predicate: ({ queryKey }) => queryKey[0] !== "reading" });
      setMessage({
        kind: "notice",
        text: on
          ? "Reading is limited to roles now. Pages that are open keep what they show until they are loaded again."
          : "Everybody in this tenant can read everything again.",
      });
    },
    onError: (e) => {
      setAsking(false);
      setMessage({ kind: "error", text: `Nothing was changed. ${e instanceof Error ? e.message : String(e)}` });
    },
  });

  const on = setting.data?.limit_reading ?? false;
  const preview = setting.data?.preview;

  return (
    <Card className="min-w-0 p-4">
      <h2 className="text-sm font-semibold text-slate-100">Who can read cards</h2>
      {message ? (
        <div
          ref={messageBox}
          tabIndex={-1}
          role={message.kind === "error" ? "alert" : "status"}
          className={
            "mt-2 break-words rounded border px-3 py-2 text-sm " +
            (message.kind === "error"
              ? "border-red-800 bg-red-950/60 text-red-200"
              : "border-emerald-800 bg-emerald-950/60 text-emerald-200")
          }
        >
          {message.text}
        </div>
      ) : null}

      {lacks ? (
        <div className="mt-2">
          <NeedsPermission action="Limiting who can read cards" permission="configure" />
        </div>
      ) : checking || setting.isPending ? (
        <div role="status" className="flex items-center gap-2 p-2 text-sm text-slate-400">
          <Spinner label="" /> Counting who sees what…
        </div>
      ) : !preview ? (
        <p role="alert" className="mt-2 text-sm text-red-300">
          The setting could not be loaded. {setting.error?.message}{" "}
          <button type="button" className="underline" onClick={() => void setting.refetch()}>Retry</button>
        </p>
      ) : (
        <>
          <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-2">
            <button
              type="button"
              role="switch"
              aria-checked={on}
              aria-label="Limit reading to roles"
              disabled={change.isPending}
              onClick={() => (on ? change.mutate(false) : setAsking(true))}
              className={
                "relative h-6 w-11 shrink-0 rounded-full border transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500 disabled:opacity-50 " +
                (on ? "border-indigo-500 bg-indigo-600" : "border-slate-600 bg-slate-800")
              }
            >
              <span aria-hidden="true" className={"absolute top-0.5 h-[18px] w-[18px] rounded-full bg-white " + (on ? "right-0.5" : "left-0.5")} />
            </button>
            <p className="min-w-0 flex-1 text-sm text-slate-200">
              <strong>Limit reading to roles: {on ? "on" : "off"}.</strong>{" "}
              {on
                ? "People and agents read only the cards, boards and nodes that one of their roles covers."
                : "Everybody in this tenant can read all cards, boards and nodes. Roles only decide who may change them."}
            </p>
          </div>

          <details className="mt-3 text-sm text-slate-300">
            <summary className="cursor-pointer text-slate-200">What this does and does not do</summary>
            <ul className="mt-2 list-disc space-y-1 pl-5">
              <li>A role with view on a board, node or workspace shows that place and everything below it. On the whole tenant, it shows everything.</li>
              <li>Something hidden is left out of lists, counts, search, notifications and emails. A link to it says that it does not exist.</li>
              <li>A card on no board and no node stays readable for everybody with a role in its workspace.</li>
              <li>Webhooks still send every event, and entities stay readable for everybody.</li>
              <li>A policy rule that denies view still applies to a single record only, not to lists.</li>
              <li>A page that is open keeps what it shows until it is loaded again.</li>
              <li>You can turn this off again at any time, even if you cannot see any card yourself.</li>
            </ul>
          </details>

          <h3 className="mt-4 text-xs font-semibold uppercase tracking-wide text-slate-400">
            {on ? "What is hidden now" : "What turning it on would hide"}
          </h3>
          {consequences(preview, on).map((text) => (
            <p key={text} className="mt-1 text-sm text-slate-300">{text}</p>
          ))}
          {preview.affected.length > 0 ? <Losses preview={preview} /> : null}
          <Button size="sm" variant="ghost" className="mt-2" disabled={setting.isFetching} onClick={() => void setting.refetch()}>
            {setting.isFetching ? "Counting…" : "Count again"}
          </Button>
        </>
      )}

      {asking && preview ? (
        <Dialog open onClose={() => setAsking(false)} title="Limit reading to roles">
          {consequences(preview, false).map((text) => (
            <p key={text} className="mb-2 text-sm text-slate-300">{text}</p>
          ))}
          <p className="text-sm text-slate-300">It takes effect within seconds, and you can turn it off again.</p>
          <div className="mt-4 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setAsking(false)}>Cancel</Button>
            <Button variant="destructive" disabled={change.isPending} onClick={() => change.mutate(true)}>
              {change.isPending ? "Turning on…" : "Limit reading"}
            </Button>
          </div>
        </Dialog>
      ) : null}
    </Card>
  );
}

function Losses({ preview }: { preview: ReadingSetting["preview"] }) {
  const [all, setAll] = useState(false);
  const rows = all ? preview.affected : preview.affected.slice(0, SHOWN);
  const more = preview.affected.length - SHOWN;
  const number = "py-1.5 pl-3 text-right tabular-nums";
  return (
    <>
      <div className="mt-2 overflow-x-auto">
        <table className="w-full text-sm">
          <caption className="sr-only">Hidden cards, boards and nodes per person or agent</caption>
          <thead>
            <tr className="border-b border-slate-800 text-xs text-slate-400">
              <th scope="col" className="py-1 text-left font-medium">Hidden from</th>
              <th scope="col" className={number + " font-medium"}>Assigned cards</th>
              <th scope="col" className={number + " font-medium"}>Cards</th>
              <th scope="col" className={number + " font-medium"}>Boards</th>
              <th scope="col" className={number + " font-medium"}>Nodes</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((p) => (
              <tr key={p.identity_id} className="border-b border-slate-900 align-top text-slate-300">
                <th scope="row" className="min-w-28 break-words py-1.5 text-left font-normal text-slate-200">
                  {p.name || p.identity_id}{" "}
                  {p.type === "human" ? null : <Badge className="normal-case">{p.type === "agent" ? "agent" : "service"}</Badge>}{" "}
                  {p.sees_nothing ? <Badge variant="amber" className="normal-case">sees nothing</Badge> : null}
                </th>
                <td className={number + (p.assigned_cards > 0 ? " font-semibold text-amber-300" : "")}>{formatNumber(p.assigned_cards)}</td>
                <td className={number}>{formatNumber(p.cards)}</td>
                <td className={number}>{formatNumber(p.boards)}</td>
                <td className={number}>{formatNumber(p.nodes)}</td>
              </tr>
            ))}
          </tbody>
          <tfoot>
            <tr className="text-xs text-slate-400">
              <th scope="row" className="py-1.5 text-left font-normal">In the tenant</th>
              <td />
              <td className={number}>{formatNumber(preview.cards)}</td>
              <td className={number}>{formatNumber(preview.boards)}</td>
              <td className={number}>{formatNumber(preview.nodes)}</td>
            </tr>
          </tfoot>
        </table>
      </div>
      {more > 0 ? (
        <Button size="sm" variant="ghost" className="mt-1" aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? "Show fewer" : `Show ${formatNumber(more)} more`}
        </Button>
      ) : null}
    </>
  );
}

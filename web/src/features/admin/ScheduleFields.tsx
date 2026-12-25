/**
 * The schedule of a rule with trigger `scheduled`, and its next runs. The rule
 * form keeps the trigger config as JSON text, so these fields read and write it.
 */
import { useEffect, useId, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Input, Select } from "@/components/ui";
import { formatDateWith } from "@/lib/format";
import { previewSchedule } from "@/lib/api";

export interface ScheduleConfig {
  frequency: string;
  time?: string;
  timezone?: string;
  weekdays?: string[];
  day_of_month?: number;
  cron?: string;
}

const WEEKDAYS = [
  ["mon", "Mon"], ["tue", "Tue"], ["wed", "Wed"], ["thu", "Thu"], ["fri", "Fri"], ["sat", "Sat"], ["sun", "Sun"],
] as const;

/** Suggestions only: older browsers have no list, and any IANA name can be typed. */
const ZONES = (Intl as { supportedValuesOf?: (key: string) => string[] }).supportedValuesOf?.("timeZone") ?? [];

const PREVIEW_DELAY_MS = 300;

const localZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";

/** The config of a new schedule: every Monday at 09:00 in the user's zone. */
export function defaultSchedule(): string {
  return JSON.stringify({ frequency: "weekly", weekdays: ["mon"], time: "09:00", timezone: localZone() });
}

/** Reads JSON text as an object, or {} when it is none. */
export function readConfig<T extends object>(text: string): Partial<T> {
  try {
    const value: unknown = JSON.parse(text);
    return value && typeof value === "object" && !Array.isArray(value) ? (value as Partial<T>) : {};
  } catch {
    return {};
  }
}

export function ScheduleFields(props: { value: string; onChange: (value: string) => void }) {
  const id = useId();
  const config = readConfig<ScheduleConfig>(props.value);
  const change = (changes: Partial<ScheduleConfig>) => props.onChange(JSON.stringify({ ...config, ...changes }));
  // The server refuses settings of another frequency.
  const changeFrequency = (frequency: string) => {
    const timezone = config.timezone;
    const time = config.time ?? "09:00";
    props.onChange(JSON.stringify({
      frequency,
      ...(frequency === "cron" ? { cron: "0 9 * * mon-fri" } : { time }),
      ...(frequency === "weekly" ? { weekdays: ["mon"] } : {}),
      ...(frequency === "monthly" ? { day_of_month: 1 } : {}),
      ...(timezone ? { timezone } : {}),
    }));
  };
  const weekdays = config.weekdays ?? [];

  return (
    <fieldset className="rounded border border-slate-800 p-3">
      <legend className="px-1 text-xs font-semibold uppercase tracking-wide text-slate-400">Schedule</legend>
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <label className="block text-sm">
          <span className="mb-1 block text-slate-300">Repeats</span>
          <Select value={config.frequency ?? ""} onChange={(e) => changeFrequency(e.target.value)}>
            {config.frequency ? null : <option value="">Choose…</option>}
            <option value="daily">Every day</option>
            <option value="weekly">Every week</option>
            <option value="monthly">Every month</option>
            <option value="cron">Cron expression</option>
          </Select>
        </label>
        {config.frequency === "cron" ? (
          <label className="block text-sm">
            <span className="mb-1 block text-slate-300">Cron expression</span>
            <Input
              className="font-mono"
              value={config.cron ?? ""}
              aria-describedby={`${id}-cron`}
              onChange={(e) => change({ cron: e.target.value })}
            />
            <span id={`${id}-cron`} className="mt-1 block text-xs text-slate-400">
              Minute, hour, day, month, weekday. The minute is one number.
            </span>
          </label>
        ) : (
          <label className="block text-sm">
            <span className="mb-1 block text-slate-300">Time</span>
            <Input type="time" value={config.time ?? ""} onChange={(e) => change({ time: e.target.value })} />
          </label>
        )}
        {config.frequency === "weekly" ? (
          <fieldset className="text-sm sm:col-span-2">
            <legend className="mb-1 text-slate-300">On</legend>
            <div className="flex flex-wrap gap-3">
              {WEEKDAYS.map(([key, label]) => (
                <label key={key} className="flex min-h-6 items-center gap-1 text-slate-300">
                  <input
                    type="checkbox"
                    checked={weekdays.includes(key)}
                    onChange={() => change({
                      weekdays: WEEKDAYS.map(([day]) => day)
                        .filter((day) => (day === key ? !weekdays.includes(day) : weekdays.includes(day))),
                    })}
                  />
                  {label}
                </label>
              ))}
            </div>
          </fieldset>
        ) : null}
        {config.frequency === "monthly" ? (
          <label className="block text-sm">
            <span className="mb-1 block text-slate-300">Day of the month</span>
            <Input
              type="number"
              min={1}
              max={31}
              value={config.day_of_month ?? ""}
              aria-describedby={`${id}-day`}
              onChange={(e) => change({ day_of_month: e.target.value ? Number(e.target.value) : undefined })}
            />
            <span id={`${id}-day`} className="mt-1 block text-xs text-slate-400">
              A shorter month uses its last day.
            </span>
          </label>
        ) : null}
        <label className="block text-sm">
          <span className="mb-1 block text-slate-300">Time zone</span>
          <Input
            value={config.timezone ?? ""}
            placeholder="UTC"
            list={`${id}-zones`}
            onChange={(e) => change({ timezone: e.target.value.trim() || undefined })}
          />
          <datalist id={`${id}-zones`}>
            {ZONES.map((zone) => <option key={zone} value={zone} />)}
          </datalist>
        </label>
      </div>
      <NextRuns config={props.value} />
    </fieldset>
  );
}

/** The next runs of a schedule as the server computes them. */
export function NextRuns(props: { config: string }) {
  const [config, setConfig] = useState(props.config);
  useEffect(() => {
    const timer = window.setTimeout(() => setConfig(props.config), PREVIEW_DELAY_MS);
    return () => window.clearTimeout(timer);
  }, [props.config]);
  const preview = useQuery({
    queryKey: ["schedule-preview", config],
    queryFn: ({ signal }) => previewSchedule(readConfig(config), signal),
    retry: false,
    staleTime: 0,
  });
  const timeZone = readConfig<ScheduleConfig>(config).timezone || "UTC";
  return (
    <div aria-live="polite" className="mt-3 text-sm">
      <p className="text-xs font-semibold uppercase tracking-wide text-slate-400">Next runs</p>
      {preview.isError ? (
        <p className="mt-1 text-xs text-amber-300">{preview.error.message}</p>
      ) : preview.data ? (
        <ol className="mt-1 space-y-0.5 text-slate-300">
          {preview.data.next_runs.map((run) => (
            <li key={run}>
              <time dateTime={run}>
                {formatDateWith(run, {
                  timeZone, weekday: "short", year: "numeric", month: "short", day: "numeric",
                  hour: "2-digit", minute: "2-digit", timeZoneName: "short",
                })}
              </time>
            </li>
          ))}
        </ol>
      ) : (
        <p className="mt-1 text-xs text-slate-400">Computing…</p>
      )}
    </div>
  );
}

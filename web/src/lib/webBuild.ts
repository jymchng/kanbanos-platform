// Which build of the web app this tab runs, and which one the server hands out
// now. The build writes its id into index.html (vite.config.ts) and the web
// image repeats it on every API answer (nginx.conf), so noticing an update
// costs no request. The id names the web files only: when nothing but the API
// server changes, a reload would bring the same app, so nobody is asked.

export const BUILD_HEADER = "X-KanbanOS-Web-Build";
// Anything else, such as the placeholder of an unprepared nginx.conf, is no id.
const BUILD_ID = /^[0-9a-f]{12}$/;

function ownBuild(): string {
  return document.querySelector<HTMLMetaElement>('meta[name="kanbanos-build"]')?.content ?? "";
}

let outdated = false;
const listeners = new Set<() => void>();

/** Compares the build named by an API answer with the one of this tab. */
export function noteServedBuild(headers: Headers | undefined): void {
  if (outdated) return;
  const served = headers?.get(BUILD_HEADER) ?? "";
  const own = ownBuild();
  if (!BUILD_ID.test(served) || !BUILD_ID.test(own) || served === own) return;
  outdated = true;
  for (const listener of listeners) listener();
}

/** True from the first answer of a newer build until the tab is reloaded. */
export function isOutdated(): boolean {
  return outdated;
}

export function onOutdated(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

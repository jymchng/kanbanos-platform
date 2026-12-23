/** Id of the shell's main landmark; the skip link and <main> must agree. */
export const MAIN_CONTENT_ID = "main-content";

/**
 * First focusable element in the shell: lets keyboard users jump past the
 * sidebar and toolbar. Visually hidden until it receives focus.
 */
export function SkipToContent() {
  return (
    <a
      href={`#${MAIN_CONTENT_ID}`}
      className="sr-only focus:not-sr-only focus:absolute focus:left-3 focus:top-3 focus:z-[70] focus:rounded focus:border focus:border-slate-700 focus:bg-slate-900 focus:px-3 focus:py-2 focus:text-sm focus:text-slate-100"
    >
      Skip to main content
    </a>
  );
}

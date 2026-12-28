// Finds text that somebody typed and that a reload would discard. It looks at
// the fields on the page instead of asking every form, so a new form is covered
// without knowing about this. A field that is saved in place still counts.

type Field = HTMLInputElement | HTMLTextAreaElement;

const NOT_TEXT = new Set(["button", "checkbox", "file", "hidden", "image", "password", "radio", "range", "reset", "search", "submit"]);

const before = new WeakMap<Field, string>();
const typedInto = new Set<Field>();

function asField(target: EventTarget | null): Field | null {
  if (target instanceof HTMLTextAreaElement) return target;
  if (!(target instanceof HTMLInputElement) || NOT_TEXT.has(target.type)) return null;
  // Searches and filters are nothing that somebody would miss.
  const purpose = `${target.getAttribute("aria-label") ?? ""} ${target.placeholder}`;
  return target.getAttribute("role") === "combobox" || /search|filter/i.test(purpose) ? null : target;
}

/** Remembers what a field held before somebody typed into it. */
export function watchTypedText(): () => void {
  const onFocus = (event: FocusEvent) => {
    const field = asField(event.target);
    if (field && !typedInto.has(field)) before.set(field, field.value);
  };
  const onInput = (event: Event) => {
    const field = asField(event.target);
    if (field) typedInto.add(field);
  };
  // Capturing, so that no form can keep the events to itself.
  document.addEventListener("focusin", onFocus, true);
  document.addEventListener("input", onInput, true);
  return () => {
    document.removeEventListener("focusin", onFocus, true);
    document.removeEventListener("input", onInput, true);
    typedInto.clear();
  };
}

export function hasUnsavedText(): boolean {
  for (const field of typedInto) {
    if (!field.isConnected) typedInto.delete(field);
    else if (field.value.trim() !== (before.get(field) ?? "").trim()) return true;
  }
  return false;
}

/** Calls the listener when the answer of hasUnsavedText may have changed. */
export function onTypedText(listener: () => void): () => void {
  document.addEventListener("input", listener);
  // A form that was sent or closed clears its fields without an event.
  const timer = setInterval(listener, 1_000);
  return () => {
    document.removeEventListener("input", listener);
    clearInterval(timer);
  };
}

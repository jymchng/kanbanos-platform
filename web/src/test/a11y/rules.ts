import { contrastRatio, parseHexColor } from "@/lib/color";

export interface A11yViolation {
  scenario: string;
  rule: string;
  target: string;
  detail: string;
}

export interface AuditOptions {
  requireLandmark?: boolean;
}

const LANDMARK =
  'header,nav,main,footer,[role="banner"],[role="navigation"],[role="main"],[role="contentinfo"],[role="complementary"],[role="region"][aria-label]';
const INTERACTIVE =
  'button,a[href],[role="button"],[role="link"],[role="tab"],[role="checkbox"],[role="switch"],[role="combobox"]';
const FORM_CONTROL = "input,select,textarea";

/** Stable text for a baseline: React ids and UUIDs change every run. */
export function normalizeToken(value: string): string {
  return value
    .replace(/:r[0-9a-z]+:/gi, ":react-id:")
    .replace(/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi, ":uuid:")
    .replace(/\s+/g, " ")
    .trim();
}

function hidden(element: Element): boolean {
  return Boolean(element.closest('[aria-hidden="true"], [inert], [hidden]'));
}

function labelledBy(element: Element): string {
  const ids = element.getAttribute("aria-labelledby") ?? "";
  return ids
    .split(/\s+/)
    .filter(Boolean)
    .map((id) => element.ownerDocument.getElementById(id)?.textContent ?? "")
    .join(" ")
    .trim();
}

function labelFor(element: Element): string {
  const id = element.getAttribute("id");
  if (id) {
    const explicit = element.ownerDocument.querySelector(`label[for="${CSS.escape(id)}"]`);
    if (explicit) return explicit.textContent ?? "";
  }
  return element.closest("label")?.textContent ?? "";
}

function accessibleName(element: Element): string {
  const aria = element.getAttribute("aria-label") ?? "";
  if (aria.trim()) return aria.trim();
  const labelled = labelledBy(element);
  if (labelled) return labelled;
  // Native <label> association (wrapping or for=) is a real accessible name.
  const label = labelFor(element);
  if (label.trim()) return label.trim();
  if (element instanceof HTMLInputElement && element.type === "button") return element.value;
  const text = element.textContent ?? "";
  if (text.trim()) return text.trim();
  return (
    element.getAttribute("title") ??
    element.getAttribute("alt") ??
    element.getAttribute("placeholder") ??
    ""
  ).trim();
}

function targetFor(element: Element): string {
  const id = element.getAttribute("id");
  const name = accessibleName(element).slice(0, 48);
  return `${element.tagName.toLowerCase()}${id ? `#${normalizeToken(id)}` : ""}${
    name ? `[name="${normalizeToken(name)}"]` : ""
  }`;
}

/** Runs the deterministic jsdom rules over one rendered scenario. */
export function auditDom(scenario: string, root: ParentNode, options: AuditOptions = {}): A11yViolation[] {
  const violations: A11yViolation[] = [];
  const documentRoot = root instanceof Document ? root : root.ownerDocument ?? document;
  const requireLandmark = options.requireLandmark ?? true;
  if (requireLandmark && !root.querySelector(LANDMARK)) {
    violations.push({ scenario, rule: "landmark", target: "document", detail: "no landmark element found" });
  }

  const ids = new Map<string, number>();
  for (const element of root.querySelectorAll("[id]")) {
    const id = element.getAttribute("id") ?? "";
    if (!id) continue;
    ids.set(id, (ids.get(id) ?? 0) + 1);
  }
  for (const [id, count] of ids) {
    if (count > 1) {
      violations.push({
        scenario, rule: "duplicate-id", target: `#${normalizeToken(id)}`, detail: `${count} elements share this id`,
      });
    }
  }

  for (const element of root.querySelectorAll(FORM_CONTROL)) {
    if (hidden(element)) continue;
    if (element instanceof HTMLInputElement && ["hidden", "button", "submit", "reset"].includes(element.type)) continue;
    const name = accessibleName(element);
    const explicitLabel =
      element.getAttribute("aria-label") ||
      labelledBy(element) ||
      labelFor(element) ||
      element.getAttribute("title");
    if (!explicitLabel) {
      violations.push({
        scenario, rule: "missing-label", target: targetFor(element),
        detail: element.getAttribute("placeholder") ? "only a placeholder names this control" : "no label or aria name",
      });
    }
    if (!name) {
      violations.push({ scenario, rule: "accessible-name", target: targetFor(element), detail: "form control has no name" });
    }
  }

  for (const element of root.querySelectorAll(INTERACTIVE)) {
    if (hidden(element)) continue;
    if (!accessibleName(element)) {
      violations.push({ scenario, rule: "accessible-name", target: targetFor(element), detail: "interactive element has no name" });
    }
  }

  // Normalize across the whole document for a stable order.
  void documentRoot;
  return violations.sort((a, b) =>
    `${a.scenario}|${a.rule}|${a.target}|${a.detail}`.localeCompare(`${b.scenario}|${b.rule}|${b.target}|${b.detail}`),
  );
}

export function violationKey(v: A11yViolation): string {
  return `${v.scenario}|${v.rule}|${v.target}|${v.detail}`;
}

/** Returns baseline entries that no longer occur, so the baseline cannot rot. */
export function staleBaselineEntries(current: A11yViolation[], baseline: string[]): string[] {
  const currentKeys = new Set(current.map(violationKey));
  return baseline.filter((key) => !currentKeys.has(key));
}

/** Returns only violations not present in the recorded baseline. */
export function newViolations(current: A11yViolation[], baseline: string[]): A11yViolation[] {
  const known = new Set(baseline);
  return current.filter((v) => !known.has(violationKey(v)));
}

const TOKEN_PAIRS: Array<{ fg: string; bg: string; min: number }> = [
  { fg: "--ink", bg: "--paper-0", min: 4.5 },
  { fg: "--ink", bg: "--paper-1", min: 4.5 },
  { fg: "--ink", bg: "--paper-2", min: 4.5 },
  { fg: "--ink-soft", bg: "--paper-0", min: 4.5 },
  { fg: "--stamp", bg: "--paper-0", min: 3 },
  { fg: "--filed", bg: "--paper-0", min: 3 },
];

/** Checks the declared Reading Room ink/paper token pairs. */
export function tokenContrastViolations(cssText: string): A11yViolation[] {
  const vars = new Map<string, string>();
  for (const match of cssText.matchAll(/(--[a-z0-9-]+):\s*(#[0-9a-fA-F]{6})/g)) vars.set(match[1], match[2]);
  const out: A11yViolation[] = [];
  for (const pair of TOKEN_PAIRS) {
    const fg = vars.get(pair.fg);
    const bg = vars.get(pair.bg);
    if (!fg || !bg) {
      out.push({ scenario: "tokens", rule: "token-contrast", target: `${pair.fg}/${pair.bg}`, detail: "token missing" });
      continue;
    }
    const fgRgb = parseHexColor(fg);
    const bgRgb = parseHexColor(bg);
    if (!fgRgb || !bgRgb) continue;
    const ratio = contrastRatio(fgRgb, bgRgb);
    if (ratio < pair.min) {
      out.push({
        scenario: "tokens", rule: "token-contrast", target: `${pair.fg}/${pair.bg}`,
        detail: `${ratio.toFixed(2)}:1 below ${pair.min}:1`,
      });
    }
  }
  return out;
}

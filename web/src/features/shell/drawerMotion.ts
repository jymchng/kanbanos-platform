export type TextDirection = "ltr" | "rtl";

/** Horizontal entrance offset: the drawer enters from its own side. */
export function drawerEnterOffset(direction: TextDirection): string {
  return direction === "rtl" ? "8px" : "-8px";
}

/** Reads the document direction; defaults to LTR outside a document. */
export function currentTextDirection(): TextDirection {
  if (typeof document === "undefined") return "ltr";
  const value = (document.documentElement.dir || document.body.dir || "ltr").toLowerCase();
  return value === "rtl" ? "rtl" : "ltr";
}

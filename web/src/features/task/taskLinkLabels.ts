export type LinkDirection = "forward" | "inverse";

export interface LinkLabels {
  forward: string;
  inverse: string;
}

/** Labels for a relationship, matching the Go domain vocabulary. */
export function linkLabels(typeKey: string): LinkLabels {
  switch (typeKey) {
    case "parent_child": return { forward: "parent of", inverse: "child of" };
    case "blocks": return { forward: "blocks", inverse: "blocked by" };
    case "depends_on": return { forward: "depends on", inverse: "depended on by" };
    case "related_to": return { forward: "relates to", inverse: "relates to" };
    case "duplicates": return { forward: "duplicates", inverse: "duplicated by" };
    case "clones": return { forward: "clones", inverse: "cloned from" };
    case "caused_by": return { forward: "caused by", inverse: "causes" };
    case "implements": return { forward: "implements", inverse: "implemented by" };
    case "tests": return { forward: "tests", inverse: "tested by" };
    case "references": return { forward: "references", inverse: "referenced by" };
    default: return { forward: typeKey, inverse: typeKey };
  }
}

export function linkLabel(typeKey: string, direction: LinkDirection): string {
  const labels = linkLabels(typeKey);
  return direction === "forward" ? labels.forward : labels.inverse;
}

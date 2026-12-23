import { GRAPH_NODE_HEIGHT, GRAPH_NODE_WIDTH, shortGraphTitle, type DependencyGraphLayout } from "./dependencyGraph";
import type { GraphHighlight } from "./dependencyGraph";
import type { GraphFilterResult, GraphFilters } from "./dependencyGraphFilters";
import type { GraphAnnotation } from "./dependencyAnnotations";

export const EXPORT_PADDING = 32;
export const EXPORT_LEGEND_HEIGHT = 76;

export interface ExportDimensions {
  width: number;
  height: number;
}

export function exportDimensions(layout: DependencyGraphLayout): ExportDimensions {
  return {
    width: Math.max(320, Math.ceil(layout.width) + EXPORT_PADDING * 2),
    height: Math.max(220, Math.ceil(layout.height) + EXPORT_PADDING * 2 + EXPORT_LEGEND_HEIGHT),
  };
}

export interface GraphExportInput {
  layout: DependencyGraphLayout;
  cycles: GraphHighlight;
  chain: GraphHighlight;
  selectedId: string | null;
  filterResult: GraphFilterResult;
  filters: GraphFilters;
  focusLabel?: string;
  title?: string;
  annotations?: GraphAnnotation[];
  showAnnotations?: boolean;
}

function escapeXML(value: string): string {
  return value
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function filterSummary(filters: GraphFilters): string {
  const parts = [
    filters.stateKey ? `state=${filters.stateKey}` : "",
    filters.assigneeId ? `assignee=${filters.assigneeId}` : "",
    filters.priority ? `priority=${filters.priority}` : "",
    filters.edgeType ? `edge=${filters.edgeType}` : "",
    filters.mode === "hide" ? "mode=hide" : "",
  ].filter(Boolean);
  return parts.length === 0 ? "No graph filters" : parts.join(" · ");
}

function swatch(x: number, y: number, color: string, label: string, kind: "node" | "edge"): string {
  const shape =
    kind === "node"
      ? `<rect x="${x}" y="${y - 6}" width="10" height="10" rx="2" fill="#0f172a" stroke="${color}" stroke-width="2"/>`
      : `<line x1="${x}" y1="${y}" x2="${x + 12}" y2="${y}" stroke="${color}" stroke-width="2.5"/>`;
  return `${shape}<text x="${x + 17}" y="${y + 4}" fill="#94a3b8" font-size="10">${escapeXML(label)}</text>`;
}

/**
 * Builds a standalone SVG of the current graph view: only the displayed
 * (focused/filtered) nodes and edges, the same highlight colors, and a legend
 * that records the focus and filter state.
 */
export function buildGraphSVG(input: GraphExportInput): string {
  const { width, height } = exportDimensions(input.layout);
  const title = input.title ?? "Board dependency graph";
  const selectedNode = input.layout.nodes.find((node) => node.id === input.selectedId);
  const focus = input.focusLabel ?? (selectedNode ? `#${selectedNode.number}` : "");

  const edges = input.layout.edges
    .map((edge) => {
      const cyclic = input.cycles.edgeIds.has(edge.id);
      const chained = input.chain.edgeIds.has(edge.id);
      const typeColor = edge.typeKey === "depends_on" ? "#22d3ee" : "#64748b";
      const stroke = cyclic ? "#ef4444" : chained ? "#f59e0b" : typeColor;
      const arrow = cyclic ? "cycle" : chained ? "chain" : edge.typeKey === "depends_on" ? "depends" : "blocks";
      const opacity = input.filterResult.dimmedEdgeIds.has(edge.id) ? 0.15 : 1;
      return `<path d="${edge.path}" fill="none" stroke="${stroke}" stroke-width="${cyclic || chained ? 2.5 : 1.5}" opacity="${opacity}" marker-end="url(#arrow-${arrow})"/>`;
    })
    .join("");

  const nodes = input.layout.nodes
    .map((node) => {
      const cyclic = input.cycles.nodeIds.has(node.id);
      const chained = input.chain.nodeIds.has(node.id);
      const selected = node.id === input.selectedId;
      const stroke = selected ? "#818cf8" : cyclic ? "#ef4444" : chained ? "#f59e0b" : node.blocked ? "#d97706" : "#334155";
      const fill = selected ? "#1e1b4b" : cyclic ? "#450a0a" : chained ? "#451a03" : node.blocked ? "#422006" : "#0f172a";
      const opacity = input.filterResult.dimmedNodeIds.has(node.id) ? 0.25 : 1;
      return `<g transform="translate(${node.x} ${node.y})" opacity="${opacity}">
        <rect width="${GRAPH_NODE_WIDTH}" height="${GRAPH_NODE_HEIGHT}" rx="8" fill="${fill}" stroke="${stroke}" stroke-width="${selected || cyclic || chained ? 2.5 : 1.2}"/>
        <text x="12" y="20" fill="#94a3b8" font-size="11" font-family="monospace">${escapeXML(`#${node.number} · ${node.stateKey}`)}</text>
        <text x="12" y="40" fill="#e2e8f0" font-size="13">${escapeXML(shortGraphTitle(node.title))}</text>
        ${node.blocked ? '<text x="12" y="58" fill="#fbbf24" font-size="10" font-weight="700">BLOCKED</text>' : ""}
        ${cyclic ? '<text x="196" y="58" text-anchor="end" fill="#f87171" font-size="10" font-weight="700">CYCLE</text>' : ""}
      </g>`;
    })
    .join("");

  const annotationChips = (() => {
    if (!input.showAnnotations || !input.annotations?.length) return "";
    const nodeById = new Map(input.layout.nodes.map((node) => [node.id, node]));
    const edgeById = new Map(input.layout.edges.map((edge) => [edge.id, edge]));
    const slots = new Map<string, number>();
    return input.annotations
      .map((note) => {
        const slotKey = `${note.targetType}:${note.targetId}`;
        const slot = slots.get(slotKey) ?? 0;
        slots.set(slotKey, slot + 1);
        let x = 0;
        let y = 0;
        if (note.targetType === "node") {
          const node = nodeById.get(note.targetId);
          if (!node) return "";
          x = node.x + 8;
          y = node.y + GRAPH_NODE_HEIGHT + 6 + slot * 16;
        } else {
          const edge = edgeById.get(note.targetId);
          const from = edge ? nodeById.get(edge.from) : undefined;
          const to = edge ? nodeById.get(edge.to) : undefined;
          if (!from || !to) return "";
          x = (from.x + GRAPH_NODE_WIDTH + to.x) / 2;
          y = (from.y + to.y) / 2 + GRAPH_NODE_HEIGHT / 2 + slot * 16;
        }
        const thread = `${note.text}${note.resolved ? " [resolved]" : ""}${note.replies.length > 0 ? ` (+${note.replies.length} ${note.replies.length === 1 ? "reply" : "replies"})` : ""}`;
        const text = thread.length > 42 ? `${thread.slice(0, 41)}…` : thread;
        const chipWidth = Math.min(240, Math.max(48, text.length * 5.5 + 10));
        return `<g><rect x="${x}" y="${y}" width="${chipWidth}" height="14" rx="3" fill="#1e293b" stroke="#64748b"/><text x="${x + 5}" y="${y + 10}" fill="#cbd5e1" font-size="9">${escapeXML(text)}</text></g>`;
      })
      .join("");
  })();

  const legendY = EXPORT_PADDING + input.layout.height + 16;
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}" role="img" aria-label="${escapeXML(title)}">
  <defs>
    <marker id="arrow-blocks" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M 0 0 L 10 5 L 0 10 z" fill="#64748b"/></marker>
    <marker id="arrow-depends" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M 0 0 L 10 5 L 0 10 z" fill="#22d3ee"/></marker>
    <marker id="arrow-cycle" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M 0 0 L 10 5 L 0 10 z" fill="#ef4444"/></marker>
    <marker id="arrow-chain" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M 0 0 L 10 5 L 0 10 z" fill="#f59e0b"/></marker>
  </defs>
  <rect width="100%" height="100%" fill="#020617"/>
  <g transform="translate(${EXPORT_PADDING} ${EXPORT_PADDING})">${edges}${nodes}${annotationChips}</g>
  <g transform="translate(${EXPORT_PADDING} ${legendY})" font-family="ui-sans-serif, system-ui, sans-serif">
    <text fill="#e2e8f0" font-size="13" font-weight="700">${escapeXML(title)}</text>
    <text y="17" fill="#94a3b8" font-size="11">${escapeXML(`${focus ? `Focus: ${focus} · ` : ""}${filterSummary(input.filters)}${input.showAnnotations && input.annotations?.length ? ` · ${input.annotations.length} notes` : ""}`)}</text>
    <g transform="translate(0 34)">
      ${swatch(0, 0, "#818cf8", "selected", "node")}
      ${swatch(82, 0, "#d97706", "blocked", "node")}
      ${swatch(160, 0, "#ef4444", "cycle", "node")}
      ${swatch(224, 0, "#64748b", "blocks", "edge")}
      ${swatch(292, 0, "#22d3ee", "depends on", "edge")}
      ${swatch(382, 0, "#f59e0b", "blocked chain", "edge")}
    </g>
  </g>
</svg>`;
}

export function downloadBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = filename;
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  URL.revokeObjectURL(url);
}

/** Rasterizes the export SVG through an offscreen canvas. */
export async function svgToPngBlob(svg: string, width: number, height: number, scale = 2): Promise<Blob> {
  const url = URL.createObjectURL(new Blob([svg], { type: "image/svg+xml;charset=utf-8" }));
  try {
    const image = new Image();
    await new Promise<void>((resolve, reject) => {
      image.onload = () => resolve();
      image.onerror = () => reject(new Error("could not rasterize the graph"));
      image.src = url;
    });
    const canvas = document.createElement("canvas");
    canvas.width = Math.ceil(width * scale);
    canvas.height = Math.ceil(height * scale);
    const context = canvas.getContext("2d");
    if (!context) throw new Error("canvas is unavailable");
    context.drawImage(image, 0, 0, canvas.width, canvas.height);
    return await new Promise<Blob>((resolve, reject) => {
      canvas.toBlob((blob) => (blob ? resolve(blob) : reject(new Error("could not encode the png"))), "image/png");
    });
  } finally {
    URL.revokeObjectURL(url);
  }
}

export interface MinimapBox {
  width: number;
  height: number;
  contentWidth: number;
  contentHeight: number;
  scale: number;
  offsetX: number;
  offsetY: number;
}

export interface MinimapRect {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface GraphViewport {
  x: number;
  y: number;
  scale: number;
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

/** Fits the graph content into the minimap, centered, preserving aspect ratio. */
export function minimapBox(
  contentWidth: number,
  contentHeight: number,
  width: number,
  height: number,
): MinimapBox {
  const cw = Math.max(1, contentWidth);
  const ch = Math.max(1, contentHeight);
  // A hidden or not-yet-laid-out container reports 0; keep the box at least
  // one pixel so offsets cannot go negative and coordinates stay meaningful.
  const w = Math.max(1, width);
  const h = Math.max(1, height);
  const scale = Math.min(w / cw, h / ch);
  return {
    width: w,
    height: h,
    contentWidth: cw,
    contentHeight: ch,
    scale,
    offsetX: (w - cw * scale) / 2,
    offsetY: (h - ch * scale) / 2,
  };
}

export function contentToMinimap(x: number, y: number, box: MinimapBox): { x: number; y: number } {
  return { x: box.offsetX + x * box.scale, y: box.offsetY + y * box.scale };
}

export function minimapToContent(x: number, y: number, box: MinimapBox): { x: number; y: number } {
  return {
    x: clamp((x - box.offsetX) / box.scale, 0, box.contentWidth),
    y: clamp((y - box.offsetY) / box.scale, 0, box.contentHeight),
  };
}

/**
 * The viewport indicator in minimap coordinates. The visible content is the
 * inverse of the pan/zoom transform, intersected with the content bounds so a
 * viewport partly outside the graph still draws a sane rectangle.
 */
export function viewportRect(
  view: GraphViewport,
  viewportWidth: number,
  viewportHeight: number,
  box: MinimapBox,
): MinimapRect {
  const scale = view.scale > 0 ? view.scale : 1;
  const left = clamp(-view.x / scale, 0, box.contentWidth);
  const top = clamp(-view.y / scale, 0, box.contentHeight);
  const right = clamp(left + Math.max(0, viewportWidth) / scale, 0, box.contentWidth);
  const bottom = clamp(top + Math.max(0, viewportHeight) / scale, 0, box.contentHeight);
  return {
    x: box.offsetX + left * box.scale,
    y: box.offsetY + top * box.scale,
    width: Math.max(0, right - left) * box.scale,
    height: Math.max(0, bottom - top) * box.scale,
  };
}

/** New pan transform that centers the clicked minimap point in the viewport. */
export function viewForMinimapPoint(
  pointX: number,
  pointY: number,
  viewScale: number,
  viewportWidth: number,
  viewportHeight: number,
  box: MinimapBox,
): { x: number; y: number } {
  const content = minimapToContent(pointX, pointY, box);
  const scale = viewScale > 0 ? viewScale : 1;
  return {
    x: viewportWidth / 2 - content.x * scale,
    y: viewportHeight / 2 - content.y * scale,
  };
}

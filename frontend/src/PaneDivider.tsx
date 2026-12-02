import { useEffect, useRef, type PointerEvent, type RefObject } from "react";
import { paneWidth } from "./terminalOrder";
import { PANEL_RESIZED } from "./terminalInput";

// The handle between the board and the panel: drag it, or focus it and use
// the arrow keys, to give the terminal the columns it needs. The size is kept
// for this browser once the drag ends. A drag lays the board out at most once
// an animation frame, however many moves arrive, and reports that the panel is
// resizing so a terminal previews the panel instead of refitting on every
// move; the drag's end refits it once. A vertical handle sizes the pane on its
// right, measured from the workspace's right edge, with Left and Right; a
// horizontal one, between panels stacked on Home (#3125), sizes the pane
// under it, measured from the workspace's bottom edge, with Up and Down. fit
// holds a size to the bounds the workspace leaves.
export function PaneDivider({ workspace, pane, size, onSize, onResizing, onDone, orientation = "vertical", fit = paneWidth, label = "Resize the panel" }: {
  workspace: RefObject<HTMLElement | null>; pane: RefObject<HTMLElement | null>; size: number | null; onSize: (size: number) => void; onResizing: (resizing: boolean) => void; onDone: (size: number) => void;
  orientation?: "vertical" | "horizontal"; fit?: (requested: number, workspace: number) => number; label?: string;
}) {
  const isVertical = orientation === "vertical";
  const dragging = useRef(0);
  const pointer = useRef<{ at: number; frame: number } | null>(null);
  const paneSize = () => {
    const bounds = pane.current?.getBoundingClientRect();
    return bounds ? isVertical ? bounds.width : bounds.height : 0;
  };
  const set = (next: number) => {
    const bounds = workspace.current?.getBoundingClientRect();
    if (!bounds) return 0;
    const clamped = fit(next, isVertical ? bounds.width : bounds.height);
    onSize(clamped);
    return clamped;
  };
  const follow = (at: number) => {
    const bounds = workspace.current?.getBoundingClientRect();
    if (dragging.current && bounds) dragging.current = set((isVertical ? bounds.right : bounds.bottom) - at);
  };
  const end = (event: PointerEvent<HTMLDivElement>) => {
    if (!dragging.current) return;
    if (event.currentTarget.hasPointerCapture(event.pointerId)) event.currentTarget.releasePointerCapture(event.pointerId);
    if (pointer.current) {
      cancelAnimationFrame(pointer.current.frame);
      follow(pointer.current.at);
      pointer.current = null;
    }
    onDone(dragging.current);
    dragging.current = 0;
    onResizing(false);
    window.dispatchEvent(new Event(PANEL_RESIZED));
  };
  useEffect(() => () => {
    if (!dragging.current) return;
    if (pointer.current) cancelAnimationFrame(pointer.current.frame);
    onResizing(false);
    window.dispatchEvent(new Event(PANEL_RESIZED));
  }, [onResizing]);
  const [grows, shrinks] = isVertical ? ["ArrowLeft", "ArrowRight"] : ["ArrowUp", "ArrowDown"];
  return <div className="pane-divider" role="separator" aria-orientation={orientation} aria-label={label} aria-valuenow={size ?? undefined} tabIndex={0}
    onPointerDown={(event) => {
      dragging.current = size ?? paneSize();
      onResizing(true);
      event.currentTarget.setPointerCapture(event.pointerId);
      event.preventDefault();
    }}
    onPointerMove={(event) => {
      if (!dragging.current) return;
      const at = isVertical ? event.clientX : event.clientY;
      if (pointer.current) { pointer.current.at = at; return; }
      pointer.current = { at, frame: requestAnimationFrame(() => { const latest = pointer.current?.at; pointer.current = null; if (latest !== undefined) follow(latest); }) };
    }}
    onPointerUp={end}
    onPointerCancel={end}
    onKeyDown={(event) => {
      if (event.key !== grows && event.key !== shrinks) return;
      event.preventDefault();
      const next = set((size ?? paneSize()) + (event.key === grows ? 48 : -48));
      if (next) onDone(next);
    }} />;
}

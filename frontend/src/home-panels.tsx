import { useRef, useState, type CSSProperties, type ReactNode, type RefObject } from "react";
import { PaneDivider } from "./PaneDivider";
import type { HomePanelName } from "./home-panel-row";

const MIN_WIDTH = 280;
const MIN_HEIGHT = 160;
const EDGE = 10;
const COLUMN_KEY = "ceo-home-column-width";
const LOWER_KEY = "ceo-home-lower-height";

const kept = (key: string) => { try { return Number(localStorage.getItem(key)) || null; } catch { return null; } };
const keep = (key: string, size: number) => { try { localStorage.setItem(key, String(size)); } catch { /* this view keeps it */ } };
// A size an edge sets, held between its own minimum and the room the side
// across the edge keeps for itself.
export const fitBetween = (min: number, other: number) => (requested: number, total: number) => Math.round(Math.min(Math.max(requested, min), Math.max(min, total - other - EDGE)));
// The track of a kept size, held to the same bounds in whatever window opens
// it, or an even share before one is kept.
export const trackBetween = (size: number | null, min: number, other: number) => size ? `clamp(${min}px, ${size}px, calc(100% - ${other + EDGE}px))` : `minmax(${min}px, 1fr)`;
// The narrowest the grid of count panels gets: one column, or two and the
// edge between them.
export const gridMinimum = (count: number) => count > 2 ? 2 * MIN_WIDTH + EDGE : MIN_WIDTH;

// Home's panels on the right of its chat (#3125), in the order they opened:
// the first takes the whole side, a second stacks under it, and a third
// opens a second column. Each edge between them drags, as the board's divider
// does, and keeps its size in this browser. Every panel stays where it is in
// one grid as others open and close, so none is drawn again.
export function HomePanels({ grid, panels, onResizing }: { grid: RefObject<HTMLElement | null>; panels: { name: HomePanelName; body: ReactNode }[]; onResizing: (resizing: boolean) => void }) {
  const lower = useRef<HTMLElement>(null);
  const side = useRef<HTMLElement>(null);
  const [column, setColumn] = useState(() => kept(COLUMN_KEY));
  const [height, setHeight] = useState(() => kept(LOWER_KEY));
  const isStacked = panels.length > 1;
  const hasColumns = panels.length > 2;
  const layout: CSSProperties = {
    gridTemplateColumns: hasColumns ? `minmax(${MIN_WIDTH}px, 1fr) ${EDGE}px ${trackBetween(column, MIN_WIDTH, MIN_WIDTH)}` : "minmax(0, 1fr)",
    gridTemplateRows: isStacked ? `minmax(${MIN_HEIGHT}px, 1fr) ${EDGE}px ${trackBetween(height, MIN_HEIGHT, MIN_HEIGHT)}` : "minmax(0, 1fr)",
  };
  const places: CSSProperties[] = [{ gridColumn: 1, gridRow: 1 }, { gridColumn: 1, gridRow: 3 }, { gridColumn: 3, gridRow: "1 / 4" }];
  return <section ref={grid} className="home-panels" style={layout}>
    {panels.map(({ name, body }, index) => <section key={name} ref={index === 1 ? lower : index === 2 ? side : undefined} className={"home-panel " + name.toLowerCase()} aria-label={name} style={places[index]}>{body}</section>)}
    {isStacked && <div className="home-edge" style={{ gridColumn: 1, gridRow: 2 }}>
      <PaneDivider workspace={grid} pane={lower} size={height} onSize={setHeight} onResizing={onResizing} onDone={(size) => keep(LOWER_KEY, size)} orientation="horizontal" fit={fitBetween(MIN_HEIGHT, MIN_HEIGHT)} label="Resize the stacked panels" />
    </div>}
    {hasColumns && <div className="home-edge" style={{ gridColumn: 2, gridRow: "1 / 4" }}>
      <PaneDivider workspace={grid} pane={side} size={column} onSize={setColumn} onResizing={onResizing} onDone={(size) => keep(COLUMN_KEY, size)} fit={fitBetween(MIN_WIDTH, MIN_WIDTH)} label="Resize the panel columns" />
    </div>}
  </section>;
}

import { useState } from "react";
import { ConnectorRow } from "./connector-row";
import type { ConnectorRow as Row } from "./connector-rows";
import { foldWords } from "./connector-scopes";
import type { ConnectorActions } from "./use-connectors";

// A titled list of rows (#3021), as Claude's "Your plugins" is: the first few
// rows, the rest folded into one line of their names, which shows them all,
// and Show all, which opens the place they come from.
export function ConnectorSection({ title, rows, limit = Infinity, empty = "", now, actions, showsOrigin = false, onOpen, onRemove, onShowAll }: {
  title: string; rows: Row[]; limit?: number; empty?: string; now: number; actions: ConnectorActions; showsOrigin?: boolean;
  onOpen: (row: Row) => void; onRemove: (row: Row) => void; onShowAll?: () => void;
}) {
  const [isUnfolded, setIsUnfolded] = useState(false);
  const shown = isUnfolded ? rows : rows.slice(0, limit);
  const folded = rows.slice(shown.length);
  if (rows.length === 0 && !empty) return null;
  return <section className="connector-section" aria-label={title}>
    <div className="connector-section-head">
      <h3>{title}</h3>
      {onShowAll && <button type="button" className="connector-show-all" onClick={onShowAll}>Show all{rows.length > limit ? " " + rows.length : ""}<span aria-hidden="true"> →</span></button>}
    </div>
    {rows.length === 0 ? <p className="connector-empty">{empty}</p> : <ul className="connector-rows">
      {shown.map((row) => <ConnectorRow key={row.key} row={row} now={now} showsOrigin={showsOrigin} actions={actions} onOpen={onOpen} onRemove={onRemove} />)}
    </ul>}
    {folded.length > 0 && <button type="button" className="connector-fold" onClick={() => setIsUnfolded(true)}>{foldWords(folded.map((row) => row.name))}</button>}
  </section>;
}

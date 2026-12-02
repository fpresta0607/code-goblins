import { groupByScope, searchRows } from "./connector-rows";
import { ConnectorSection } from "./connector-section";
import type { ConnectorViewProps } from "./connector-view-props";

// A search over the whole snapshot, in the browser, as he types (#3021):
// every match grouped by where it lives, each saying its project or goblin.
// Nothing is read or checked to answer it. When nothing matches it says so
// and offers Discover.
export function ConnectorSearchView({ rows, now, actions, onOpen, onRow, onRemove, search }: ConnectorViewProps & { search: string }) {
  const found = searchRows(rows, search);
  if (found.length === 0) return <div className="connector-nothing" role="status">
    <strong>Nothing matched “{search.trim()}”</strong>
    <p>No connector here has that name, URL, tool or credential name.</p>
    <button type="button" onClick={() => onOpen({ kind: "discover" })}>Search Discover instead</button>
  </div>;
  return <>{groupByScope(found).map((group) => <ConnectorSection key={group.title} title={group.title} rows={group.rows} showsOrigin now={now} actions={actions} onOpen={onRow} onRemove={onRemove} />)}</>;
}

import { ConnectorPlaceHead } from "./connector-place-head";
import { groupByGroup } from "./connector-rows";
import { ConnectorSection } from "./connector-section";
import { YOURS_GROUPS } from "./connector-status";
import type { ConnectorViewProps } from "./connector-view-props";

// Your Claude and Codex: the connectors of the Overlord's Claude account and
// the servers of his Claude and Codex user config, which his own sessions load
// and goblins start without. They are checked with this PC.
export function ConnectorYoursView({ snapshot, rows, now, actions, onRow, onRemove }: ConnectorViewProps) {
  const groups = groupByGroup(rows.filter((row) => row.scope === "yours"), YOURS_GROUPS);
  return <>
    <ConnectorPlaceHead title="Your Claude and Codex" level={snapshot.machine} refresh={{ level: "machine", scope: "" }} refreshLabel="Refresh this PC" now={now} actions={actions} />
    {groups.length > 0
      ? groups.map((group) => <ConnectorSection key={group.group} title={group.title} rows={group.rows} now={now} actions={actions} onOpen={onRow} onRemove={onRemove} />)
      : <p className="connector-empty">Your Claude and Codex have no connector or server of their own.</p>}
  </>;
}

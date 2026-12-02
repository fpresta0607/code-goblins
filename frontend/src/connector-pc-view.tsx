import { ConnectorPlaceHead } from "./connector-place-head";
import { groupByGroup, PC_GROUPS } from "./connector-rows";
import { ConnectorSection } from "./connector-section";
import type { ConnectorViewProps } from "./connector-view-props";

// This PC, checked once for the machine: what every goblin on it gets with no
// grant, its command-line tools, its harness sign-ins, the credential names in
// its user environment and what is built in.
export function ConnectorPcView({ snapshot, rows, now, actions, onRow, onRemove }: ConnectorViewProps) {
  return <>
    <ConnectorPlaceHead title="This PC" level={snapshot.machine} refresh={{ level: "machine", scope: "" }} refreshLabel="Refresh this PC" now={now} actions={actions} />
    {groupByGroup(rows.filter((row) => row.scope === "global"), PC_GROUPS).map((group) => <ConnectorSection key={group.group} title={group.title} rows={group.rows} now={now} actions={actions} onOpen={onRow} onRemove={onRemove} />)}
  </>;
}

import { ConnectorPlaceHead } from "./connector-place-head";
import { projectRows } from "./connector-rows";
import { ConnectorSection } from "./connector-section";
import type { ConnectorViewProps } from "./connector-view-props";

// Every project, one git repository each, a row each, those with a goblin
// running first.
export function ConnectorProjectsView({ snapshot, now, actions, onRow, onRemove }: ConnectorViewProps) {
  return <>
    <ConnectorPlaceHead title="Projects" now={now} actions={actions} />
    <ConnectorSection title="Every project" rows={projectRows(snapshot)} empty="No project is listed." now={now} actions={actions} onOpen={onRow} onRemove={onRemove} />
  </>;
}

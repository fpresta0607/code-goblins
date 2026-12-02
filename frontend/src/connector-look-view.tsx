import { needsLook } from "./connector-rows";
import { ConnectorSection } from "./connector-section";
import type { ConnectorViewProps } from "./connector-view-props";

// Needs a look (#3002): every item of any scope whose status is trouble, each
// saying where it lives, with Remove in its menu and its detail view.
export function ConnectorLookView({ rows, now, actions, onRow, onRemove }: ConnectorViewProps) {
  return <ConnectorSection title="Needs a look" rows={needsLook(rows)} empty="Nothing needs a look." showsOrigin now={now} actions={actions} onOpen={onRow} onRemove={onRemove} />;
}

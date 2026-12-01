import type { ConnectorActions } from "./use-connectors";
import type { Place } from "./connector-place";
import type { ConnectorRow } from "./connector-rows";
import type { ConnectorSnapshot } from "./connector-snapshot";

// What every view of the Connectors page is given: the snapshot, every row of
// it, the clock, what a click can do, how to open a place, how to open a row,
// which opens its connector's detail view or its project's or goblin's page,
// and how to ask before a row is removed.
export interface ConnectorViewProps {
  snapshot: ConnectorSnapshot;
  rows: ConnectorRow[];
  now: number;
  actions: ConnectorActions;
  nameOf: (task: string) => string;
  onOpen: (place: Place) => void;
  onRow: (row: ConnectorRow) => void;
  onRemove: (row: ConnectorRow) => void;
}

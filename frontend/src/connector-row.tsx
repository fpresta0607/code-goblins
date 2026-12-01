import { Avatar } from "./Avatar";
import { isRemovable } from "./connector-detail";
import { ConnectorLogo } from "./connector-logo";
import { placeKey } from "./connector-place";
import { quietLine, type ConnectorRow as Row } from "./connector-rows";
import { Icon } from "./Icon";
import { PanelMore } from "./panel-more";
import type { PanelControl } from "./panel-row";
import type { ConnectorActions } from "./use-connectors";

// One row of the Connectors page (#3021), laid out as Claude lays out a
// plugin: its logo or initial, or a goblin's picture from the board, its name
// in proper case and one quiet line,
// its status in a word behind a small dot, then where it lives or what it is.
// Only verified is green and only trouble is amber. The whole row opens: a
// connector's detail view, or a project's or goblin's page, which a chevron
// marks. A connector's three-dot menu holds Refresh and Remove.
export function ConnectorRow({ row, now, showsOrigin = false, actions, onOpen, onRemove }: {
  row: Row; now: number; showsOrigin?: boolean; actions: ConnectorActions; onOpen: (row: Row) => void; onRemove: (row: Row) => void;
}) {
  const tone = row.isChecking ? "quiet" : row.tone;
  const label = showsOrigin && row.origin ? row.name + ", " + row.origin : row.name;
  const { refresh } = row;
  const controls: PanelControl[] = [
    ...(refresh && !row.isChecking ? [{ id: "refresh", name: "Refresh", label: "Refresh " + row.name, icon: "refresh" as const, importance: 0, onPress: () => actions.refresh(refresh) }] : []),
    ...(isRemovable(row) && !actions.isBusy ? [{ id: "remove", name: "Remove", label: "Remove " + label, icon: "trash" as const, importance: 0, onPress: () => onRemove(row) }] : []),
  ];
  const line = quietLine(row, now, showsOrigin);
  return <li className="connector-row" data-place={row.isPlace ? placeKey(row.place) : "connector:" + row.key}>
    {row.persona ? <Avatar persona={row.persona} small />
      : row.isPlace ? <span className="connector-logo" aria-hidden="true"><span className="connector-initial">{row.name.charAt(0).toUpperCase()}</span></span> : <ConnectorLogo name={row.logoName} />}
    <span className="connector-row-text">
      <button type="button" className="connector-open" aria-label={label} onClick={() => onOpen(row)}>
        {row.kind === "credential" ? <code>{row.name}</code> : row.name}
      </button>
      {line && <span className={"connector-quiet is-" + tone}>{tone !== "quiet" && <i className="connector-dot" aria-hidden="true" />}<span>{line}</span></span>}
    </span>
    {row.isPlace ? <span className="connector-chevron"><Icon name="chevron" /></span>
      : controls.length > 0 && <span className="connector-row-menu"><PanelMore controls={controls} label={"More for " + label} /></span>}
  </li>;
}

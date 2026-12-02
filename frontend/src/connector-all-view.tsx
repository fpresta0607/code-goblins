import { groupByScope, needsLook, projectRows } from "./connector-rows";
import { ConnectorSection } from "./connector-section";
import type { ConnectorViewProps } from "./connector-view-props";

// Every connector at a glance (#3021), as Claude's plugins page opens: what
// needs a look, then This PC, the projects where the tree is not beside it,
// and your Claude and Codex, the first few rows of each and the rest folded,
// each with Show all. Where the tree is not beside it, Discover closes it.
// Narrowed to one harness or account, it lists that one's rows grouped by
// where they live, each saying its project or goblin, as a search does.
export function ConnectorAllView({ snapshot, rows, now, actions, onOpen, onRow, onRemove, account = "" }: ConnectorViewProps & { account?: string }) {
  const section = { now, actions, onOpen: onRow, onRemove };
  if (account) {
    const groups = groupByScope(rows);
    return groups.length ? <>{groups.map((group) => <ConnectorSection key={group.title} {...section} title={group.title} rows={group.rows} showsOrigin />)}</>
      : <p className="connector-empty">Nothing here belongs to {account}.</p>;
  }
  return <>
    <ConnectorSection {...section} title="Needs a look" rows={needsLook(rows)} limit={4} showsOrigin onShowAll={() => onOpen({ kind: "look" })} />
    <ConnectorSection {...section} title="This PC" rows={rows.filter((row) => row.scope === "global")} limit={3} onShowAll={() => onOpen({ kind: "pc" })} />
    <div className="connector-narrow-only">
      <ConnectorSection {...section} title="Projects" rows={projectRows(snapshot)} limit={3} onShowAll={() => onOpen({ kind: "projects" })} />
    </div>
    <ConnectorSection {...section} title="Your Claude and Codex" rows={rows.filter((row) => row.scope === "yours")} limit={3} onShowAll={() => onOpen({ kind: "yours" })} />
    <div className="connector-narrow-only">
      <button type="button" className="connector-discover-entry" onClick={() => onOpen({ kind: "discover" })}>Discover connectors you can add<span aria-hidden="true"> →</span></button>
    </div>
  </>;
}

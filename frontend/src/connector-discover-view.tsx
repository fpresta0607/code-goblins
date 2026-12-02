import { useState } from "react";
import { message } from "./api";
import { AddConnectorDialog } from "./add-connector-dialog";
import { discoverEntries, discoverLine, filterEntries, type DiscoverEntry, type DiscoverKind } from "./connector-discover";
import { ConnectorLogo } from "./connector-logo";
import type { ConnectorViewProps } from "./connector-view-props";
import { Icon } from "./Icon";

const KINDS: [DiscoverKind, string][] = [["all", "All"], ["service", "Services"], ["mcp", "MCP servers"]];

// Discover (#3021): the connectors a project can add, from the supervisor's
// catalog and from his other projects, split into All, Services and MCP
// servers and narrowed by the page's search. Each row's plus button asks
// which project and what Add will do, and what Add did is said above the list.
export function ConnectorDiscoverView({ snapshot, rows, actions, search, fallbackFocus }: ConnectorViewProps & { search: string; fallbackFocus: string }) {
  const [kind, setKind] = useState<DiscoverKind>("all");
  const [adding, setAdding] = useState<DiscoverEntry>();
  const [error, setError] = useState("");
  const [isAdding, setIsAdding] = useState(false);
  const [done, setDone] = useState("");
  const projects = snapshot.projects.map((project) => project.name);
  const entries = filterEntries(discoverEntries(snapshot.catalog, rows, projects), kind, search);
  const close = () => { setAdding(undefined); setError(""); };
  const add = async (entry: DiscoverEntry, project: string) => {
    setIsAdding(true);
    try {
      await actions.add(project, entry.key, entry.from);
      setDone(entry.kind === "mcp" ? "Asked the CEO to add " + entry.name + " to " + project + "'s .mcp.json." : "Added " + entry.name + " to " + project + ".");
      close();
    } catch (refusal: unknown) {
      setError(message(refusal));
    } finally { setIsAdding(false); }
  };
  return <>
    <div className="connector-switch" role="group" aria-label="Kind of connector">
      {KINDS.map(([each, label]) => <button key={each} type="button" aria-pressed={kind === each} onClick={() => setKind(each)}>{label}</button>)}
    </div>
    {done && <p className="connector-done" role="status"><Icon name="check" />{done}</p>}
    {entries.length === 0 ? <p className="connector-empty">{search.trim() ? "Nothing to add matched “" + search.trim() + "”." : "Every project already has each of these."}</p>
      : <ul className="connector-rows" aria-label="Connectors you can add">
        {entries.map((entry) => <li key={entry.key} className="connector-row">
          <ConnectorLogo name={entry.logoName} />
          <span className="connector-row-text"><strong>{entry.name}</strong><span className="connector-quiet is-quiet"><span>{discoverLine(entry)}</span></span></span>
          <button type="button" className="connector-add-one" aria-label={"Add " + entry.name + ", " + discoverLine(entry)} disabled={actions.isBusy} onClick={() => { setDone(""); setAdding(entry); }}><Icon name="plus" /></button>
        </li>)}
      </ul>}
    {adding && <AddConnectorDialog entry={adding} projects={projects} error={error} isAdding={isAdding} fallbackFocus={fallbackFocus} onCancel={close} onAdd={(project) => void add(adding, project)} />}
  </>;
}

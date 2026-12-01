import { placeKey, type Place } from "./connector-place";
import { needsLook, type ConnectorRow } from "./connector-rows";
import { pcCount, treeProjects, yoursCount } from "./connector-scopes";
import type { ConnectorSnapshot } from "./connector-snapshot";
import { Icon } from "./Icon";

// Where connectors live, as a quiet list of places (#3010, #3021): Needs a
// look, every connector, This PC, your Claude and Codex, then each project,
// one git repository, with the goblins running in it under it, and Discover
// last. Each opens its page; the one open is marked, and a small dot marks a
// project or goblin with something to look at.
export function ConnectorTree({ snapshot, rows, nameOf, place, onOpen }: {
  snapshot: ConnectorSnapshot; rows: ConnectorRow[]; nameOf: (task: string) => string; place: Place; onOpen: (place: Place) => void;
}) {
  const projects = treeProjects(snapshot, nameOf);
  const attention = needsLook(rows).length;
  const here = placeKey(place.kind === "home" ? { kind: "all" } : place.kind === "connector" ? place.from : place);
  const node = (target: Place, label: string, count?: number, isTroubled = false, kind = "") => <button type="button" className={"connector-node" + kind} data-place={placeKey(target)}
    aria-current={placeKey(target) === here ? "location" : undefined} aria-label={label + (count === undefined ? "" : ", " + count) + (isTroubled && target.kind !== "look" ? ", needs a look" : "")} onClick={() => onOpen(target)}>
    {isTroubled && <i className="connector-dot" aria-hidden="true" />}<span>{label}</span>{count !== undefined && <small>{count}</small>}
  </button>;
  return <nav className="connector-tree" aria-label="Where connectors live">
    {attention > 0 && node({ kind: "look" }, "Needs a look", attention, true)}
    {node({ kind: "all" }, "All", rows.length)}
    {node({ kind: "pc" }, "This PC", pcCount(snapshot))}
    {node({ kind: "yours" }, "Your Claude and Codex", yoursCount(snapshot))}
    <button type="button" className="connector-tree-label" data-place="projects" aria-current={here === "projects" ? "location" : undefined} onClick={() => onOpen({ kind: "projects" })}>Projects</button>
    {projects.shown.map((project) => <div key={project.name} className="connector-tree-project">
      {node({ kind: "project", project: project.name }, project.name, project.count, project.isTroubled)}
      {project.goblins.map((goblin) => <div key={goblin.task}>{node({ kind: "goblin", task: goblin.task }, goblin.name, undefined, goblin.isTroubled, " is-goblin")}</div>)}
    </div>)}
    {projects.more > 0 && <button type="button" className="connector-node is-more" onClick={() => onOpen({ kind: "projects" })}><span>{projects.more} more</span></button>}
    <button type="button" className="connector-node is-discover" data-place="discover" aria-current={here === "discover" ? "location" : undefined} onClick={() => onOpen({ kind: "discover" })}>
      <Icon name="plus" /><span>Discover</span>
    </button>
  </nav>;
}

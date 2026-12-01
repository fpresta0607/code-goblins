import { Avatar } from "./Avatar";
import { placeKey, type Place } from "./connector-place";
import { needsLook, type ConnectorRow } from "./connector-rows";
import { scopeCount, treeProjects } from "./connector-scopes";
import type { ConnectorSnapshot } from "./connector-snapshot";
import { Icon } from "./Icon";
import type { Persona } from "./workflow";

// Where connectors live, as a quiet list of places (#3010, #3021): Needs a
// look, every connector, This PC, your Claude and Codex, then each project,
// one git repository, with the goblins running in it under it, each with its
// picture from the board, and Discover last. Each opens its page; the one
// open is marked, and a small dot marks a project or goblin with something to
// look at. The counts are of the rows given, which the harness switch narrows.
export function ConnectorTree({ snapshot, rows, nameOf, personaOf, place, onOpen }: {
  snapshot: ConnectorSnapshot; rows: ConnectorRow[]; nameOf: (task: string) => string; personaOf: (task: string) => Persona; place: Place; onOpen: (place: Place) => void;
}) {
  const projects = treeProjects(snapshot, rows, nameOf, personaOf);
  const attention = needsLook(rows).length;
  const here = placeKey(place.kind === "home" ? { kind: "all" } : place.kind === "connector" ? place.from : place);
  const node = (target: Place, label: string, count?: number, isTroubled = false, persona?: Persona) => <button type="button" className={"connector-node" + (persona ? " is-goblin" : "")} data-place={placeKey(target)}
    aria-current={placeKey(target) === here ? "location" : undefined} aria-label={label + (count === undefined ? "" : ", " + count) + (isTroubled && target.kind !== "look" ? ", needs a look" : "")} onClick={() => onOpen(target)}>
    {persona && <Avatar persona={persona} small />}{isTroubled && <i className="connector-dot" aria-hidden="true" />}<span>{label}</span>{count !== undefined && <small>{count}</small>}
  </button>;
  return <nav className="connector-tree" aria-label="Where connectors live">
    {attention > 0 && node({ kind: "look" }, "Needs a look", attention, true)}
    {node({ kind: "all" }, "All", rows.length)}
    {node({ kind: "pc" }, "This PC", scopeCount(rows, "global"))}
    {node({ kind: "yours" }, "Your Claude and Codex", scopeCount(rows, "yours"))}
    <button type="button" className="connector-tree-label" data-place="projects" aria-current={here === "projects" ? "location" : undefined} onClick={() => onOpen({ kind: "projects" })}>Projects</button>
    {projects.shown.map((project) => <div key={project.name} className="connector-tree-project">
      {node({ kind: "project", project: project.name }, project.name, project.count, project.isTroubled)}
      {project.goblins.map((goblin) => <div key={goblin.task}>{node({ kind: "goblin", task: goblin.task }, goblin.name, undefined, goblin.isTroubled, goblin.persona)}</div>)}
    </div>)}
    {projects.more > 0 && <button type="button" className="connector-node is-more" onClick={() => onOpen({ kind: "projects" })}><span>{projects.more} more</span></button>}
    <button type="button" className="connector-node is-discover" data-place="discover" aria-current={here === "discover" ? "location" : undefined} onClick={() => onOpen({ kind: "discover" })}>
      <Icon name="plus" /><span>Discover</span>
    </button>
  </nav>;
}

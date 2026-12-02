// Where the Connectors page is (#3010, #3021): its home, every connector,
// Needs a look, one of its scopes, one project or goblin of them, Discover,
// or one connector's detail view, which goes back to where it was opened. The
// home is the tree; where the page is wide it shows every connector beside it.
export type Place =
  | { kind: "home" }
  | { kind: "all" }
  | { kind: "look" }
  | { kind: "pc" }
  | { kind: "yours" }
  | { kind: "projects" }
  | { kind: "project"; project: string }
  | { kind: "goblin"; task: string }
  | { kind: "discover" }
  | { kind: "connector"; key: string; from: Place };

export const HOME: Place = { kind: "home" };

export function placeKey(place: Place): string {
  switch (place.kind) {
    case "project": return "project:" + place.project;
    case "goblin": return "goblin:" + place.task;
    case "connector": return "connector:" + place.key;
    default: return place.kind;
  }
}

// The way back from a place: a connector goes back to where it was opened, a
// goblin to its project, a project to Projects, and every other place to the
// home, which has none.
export function backTo(place: Place, goblinProject: string): Place | undefined {
  switch (place.kind) {
    case "home": case "all": return undefined;
    case "connector": return place.from;
    case "goblin": return { kind: "project", project: goblinProject };
    case "project": return { kind: "projects" };
    default: return HOME;
  }
}

// A place's title, as its page and the way back to it say it. nameOf is how a
// goblin is called by its task.
export function placeTitle(place: Place, nameOf: (task: string) => string): string {
  switch (place.kind) {
    case "home": return "Connectors";
    case "all": return "All connectors";
    case "look": return "Needs a look";
    case "pc": return "This PC";
    case "yours": return "Your Claude and Codex";
    case "projects": return "Projects";
    case "project": return place.project;
    case "goblin": return nameOf(place.task);
    case "discover": return "Discover";
    case "connector": return "";
  }
}

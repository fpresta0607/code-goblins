import { useResource } from "./api";
import { object, string, strings, type Session, type Snapshot, type Task } from "./types";
import { harnessName } from "./workflow";
import { ownsTaskSession, sessionModel } from "./lineageTree";
import { harnessMark, modelMark } from "./connectors";
import { ConnectorMark } from "./ConnectorMark";
import { Disclosure } from "./Disclosure";
import { Icon } from "./Icon";
import { EngineSelector } from "./engine-selector";
import { linkedText } from "./messageText";
import { LoadingLine } from "./loading-line";

export function parseWorkspace(value: unknown) {
  const v = object(value);
  return { project: string(v.project), repository: string(v.repository), root: string(v.root), branch: string(v.branch), harness: string(v.harness), notes: strings(v.notes) };
}

// Where a task's or a session's work lives and what it runs on: the
// Workspace and Harness sections of its panel, each closed until it is
// opened, like the sections below them. The CEO's own are in Settings
// (#3041). What a goblin reaches is no section here: its panel links to the
// Connectors page, which lists every goblin's connectors once (#2303).
export function WorkspaceDetails({ task, node, snapshot, onConnectors }: { task?: Task; node?: Session; snapshot: Snapshot; onConnectors: () => void }) {
  const child = !!node && !ownsTaskSession(node, task);
  const queued = !!task && !task.generation;
  const isArchived = !!task?.archived;
  const path = "/api/workspace" + (task ? "?task=" + encodeURIComponent(task.id) + "&generation=" + encodeURIComponent(task.generation) : "");
  const unlinked = !!node && !task;
  const resource = useResource(!queued && !unlinked && !isArchived ? path : null, parseWorkspace);
  const details = resource.data;
  // A task placed on another machine is that machine's to change, so its
  // harness and model are read here alone, as it was given them.
  const placed = task?.machine ? task : undefined;
  const harnessId = placed ? placed.harness : details ? child ? node.harness : details.harness : "";
  const harness = harnessId ? harnessName(harnessId) : "";
  // A task's own session names no model here, as its box's model button
  // shows it; a child session names the model it reported of itself.
  const model = placed ? placed.model : details && child ? sessionModel(node, task) : "";
  const provider = modelMark(model);
  const hasConnectors = !child && !!task && !queued && !isArchived;
  return <>
    <Disclosure kind="workspace-details" title="Workspace">
      {unlinked ? <p className="muted">No working folder.</p> : isArchived ? <p className="workspace-project">{task?.project || "Project not recorded"}</p> : queued ? <p className="workspace-project">{task.project || "Project not specified"}</p> : resource.error ? <button className="icon-button raised" aria-label="Retry" onClick={resource.reload}><Icon name="refresh" /></button> : !details ? <LoadingLine text="Reading workspace" /> : <>
        <dl>{[["Repository", details.repository], ["Branch", details.branch], [child ? "Owning task folder" : "Working folder", details.root]].filter(([, value]) => value).map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>
        {details.notes.map((note) => <p key={note}>{linkedText(note)}</p>)}
      </>}
    </Disclosure>
    <Disclosure kind="harness" title="Harness">
      {task && !child && !placed ? <EngineSelector key={task.id + task.generation} task={task} instance={snapshot.instance} /> : <ul className="connection-list" aria-label="Harness and model">
        {harness && <li><ConnectorMark mark={harnessMark(harnessId)} label={harness} /><span className="connection-name">{harness}</span></li>}
        {model && <li><ConnectorMark mark={provider.mark} label={provider.provider} /><span className="connection-name">{model}<span className="chip">Model</span></span></li>}
      </ul>}
    </Disclosure>
    {hasConnectors && <button type="button" className="connectors-link" onClick={onConnectors}><Icon name="plug" />Connectors<Icon name="next" /></button>}
  </>;
}

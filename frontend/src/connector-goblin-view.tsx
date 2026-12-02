import { ConnectorPlaceHead } from "./connector-place-head";
import { goblinScope } from "./connector-scopes";
import { ConnectorSection } from "./connector-section";
import type { ConnectorViewProps } from "./connector-view-props";

// One goblin, read from its own session record (#3010): the servers its own
// session loaded, failed to load or is starting, what of its project it is
// given, and what it is not, folded. A goblin whose session does not say what
// it loaded says so.
export function ConnectorGoblinView({ snapshot, rows, now, actions, nameOf, onRow, onRemove, task }: ConnectorViewProps & { task: string }) {
  const goblin = snapshot.goblins.find((each) => each.task === task);
  if (!goblin) return <p className="connector-empty">This goblin is not running.</p>;
  const { given, notGiven, session } = goblinScope(rows, task);
  const section = { now, actions, onOpen: onRow, onRemove };
  return <>
    <ConnectorPlaceHead title={nameOf(task)} level={goblin} refresh={{ level: "goblin", scope: task }} refreshLabel={"Refresh " + nameOf(task)} now={now} actions={actions} />
    {goblin.note && <p className="connector-note">{goblin.note}</p>}
    <ConnectorSection {...section} title="Its session" rows={session} empty="Its session has recorded no servers yet." />
    <ConnectorSection {...section} title={"Given from " + goblin.project} rows={given} empty="It is given none of them." />
    <ConnectorSection {...section} title="Not given" rows={notGiven} limit={0} />
  </>;
}

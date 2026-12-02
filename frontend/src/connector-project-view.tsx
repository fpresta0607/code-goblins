import type { BrowserLogin } from "./browser-logins";
import { BrowserLoginRow } from "./browser-login-row";
import { ConnectorPlaceHead } from "./connector-place-head";
import { goblinRows, goblinsOf } from "./connector-rows";
import { projectConnectors } from "./connector-scopes";
import { ConnectorSection } from "./connector-section";
import type { ConnectorViewProps } from "./connector-view-props";

// One project, one git repository, checked once however many goblins it has
// (#3010): its connectors, the MCP servers its repository declares and the
// services Code Goblins keeps for it, trouble first; its browser logins; and
// the goblins that run in it. Signing out of or forgetting a login acts
// through one of those goblins.
export function ConnectorProjectView({ snapshot, rows, now, actions, nameOf, personaOf, onRow, onRemove, project: name, onForget }: ConnectorViewProps & {
  project: string; onForget: (login: BrowserLogin, project: string) => void;
}) {
  const project = snapshot.projects.find((each) => each.name === name);
  if (!project) return <p className="connector-empty">This project is not in the saved snapshot.</p>;
  const goblins = goblinsOf(snapshot, name);
  const canActOnLogins = goblins.length > 0;
  const section = { now, actions, onOpen: onRow, onRemove };
  return <>
    <ConnectorPlaceHead title={name} level={project} refresh={{ level: "project", scope: name }} refreshLabel={"Refresh " + name} now={now} actions={actions} />
    <ConnectorSection {...section} title="Connectors" rows={projectConnectors(rows, name)} limit={8} empty="It declares no connector." />
    {project.browserLogins.length > 0 && <section className="connector-section" aria-label="Browser logins">
      <div className="connector-section-head"><h3>Browser logins</h3></div>
      {!canActOnLogins && <p className="connector-empty">Sign out and Forget need a goblin running in this project.</p>}
      <ul className="connector-logins" aria-label="Browser logins">
        {project.browserLogins.map((login) => <BrowserLoginRow key={login.id} login={login} now={now} isBusy={actions.isBusy || !canActOnLogins}
          onSignOut={() => actions.endLogin(name, login.id, "sign-out")} onForget={() => onForget(login, name)} />)}
      </ul>
    </section>}
    <ConnectorSection {...section} title="Goblins" rows={goblinRows({ ...snapshot, goblins }, nameOf, personaOf)} empty="No goblin is running in this project." />
  </>;
}

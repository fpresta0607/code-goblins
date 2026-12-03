import { useResource } from "./api";
import { harnessMark } from "./connectors";
import { ConnectorMark } from "./ConnectorMark";
import { DevDriveSetting } from "./dev-drive-setting";
import { Icon } from "./Icon";
import { linkedText } from "./messageText";
import { isCeoRestartOffered, RestartCeoButton } from "./restart-ceo-button";
import type { Snapshot } from "./types";
import { harnessName } from "./workflow";
import { parseWorkspace } from "./WorkspaceDetails";
import { LoadingLine } from "./loading-line";

// The CEO's part of Settings (#3041), as its panel held it: where it works,
// the dev drive, and its harness with Restart, which picks the harness it
// restarts on.
export function CeoSettings({ snapshot }: { snapshot: Snapshot }) {
  const resource = useResource("/api/workspace", parseWorkspace);
  const details = resource.data;
  const harness = details ? harnessName(details.harness) : "";
  return <>
    {resource.error ? <button className="icon-button raised" aria-label="Retry" onClick={resource.reload}><Icon name="refresh" /></button> : !details ? <LoadingLine text="Reading workspace" /> : <>
      <dl>{[["Repository", details.repository], ["Branch", details.branch], ["CEO project root", details.root]].filter(([, value]) => value).map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>
      {details.notes.map((note) => <p key={note}>{linkedText(note)}</p>)}
    </>}
    {snapshot.dev_drive && <DevDriveSetting drive={snapshot.dev_drive} instance={snapshot.instance} />}
    {!isCeoRestartOffered(snapshot) && harness && <ul className="connection-list" aria-label="Harness and model">
      <li><ConnectorMark mark={harnessMark(details?.harness || "")} label={harness} /><span className="connection-name">{harness}</span></li>
    </ul>}
    <RestartCeoButton snapshot={snapshot} />
  </>;
}

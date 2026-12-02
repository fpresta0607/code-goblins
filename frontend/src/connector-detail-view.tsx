import { useState } from "react";
import { Avatar } from "./Avatar";
import { detailFields, isRemovable, SHOWN_TOOLS, statusText } from "./connector-detail";
import { ConnectorLogo } from "./connector-logo";
import { toolWords } from "./connector-names";
import { kindWords, type ConnectorRow } from "./connector-rows";
import { grantRows } from "./connector-scopes";
import { repairLabel, repairWords } from "./connector-status";
import { Icon } from "./Icon";
import type { ConnectorActions } from "./use-connectors";
import type { Persona } from "./workflow";

// One connector's detail view (#3021), as Claude's is for a plugin: its logo,
// name and one quiet line with what it can do now beside them, then its
// status, the details its row no longer spells out, its credential names and
// tools, the goblins of its project that can be given it, each with its
// picture from the board, and Remove at its
// foot. Credential names only, never values.
export function ConnectorDetailView({ row, rows, now, actions, nameOf, personaOf, onRemove }: {
  row: ConnectorRow; rows: ConnectorRow[]; now: number; actions: ConnectorActions; nameOf: (task: string) => string; personaOf: (task: string) => Persona; onRemove: (row: ConnectorRow) => void;
}) {
  const [isAllTools, setIsAllTools] = useState(false);
  const [copied, setCopied] = useState("");
  const tone = row.isChecking ? "quiet" : row.tone;
  const repairs = row.level === "project" && !row.isChecking ? row.actions : [];
  const goblins = grantRows(rows, row);
  const tools = isAllTools ? row.tools : row.tools.slice(0, SHOWN_TOOLS);
  const { refresh } = row;
  const copy = (value: string) => {
    void navigator.clipboard.writeText(value).then(() => setCopied(value), () => setCopied(""));
  };
  const grantButton = (each: ConnectorRow, goblinName: string) => <button type="button" disabled={actions.isBusy}
    aria-label={(each.grant === "grant" ? "Connect " + row.name + " to " : "Disconnect " + row.name + " from ") + goblinName}
    onClick={() => actions.grant(each.task, each.connection, each.grant === "grant")}>{each.grant === "grant" ? "Connect" : "Disconnect"}</button>;
  return <article className="connector-detail" aria-label={row.name}>
    <header className="connector-detail-head">
      <ConnectorLogo name={row.logoName} />
      <div className="connector-detail-title">
        <h3>{row.kind === "credential" ? <code>{row.name}</code> : row.name}</h3>
        <span className={"connector-quiet is-" + tone}>{tone !== "quiet" && <i className="connector-dot" aria-hidden="true" />}<span>{[row.isChecking ? "Rechecking" : row.word, kindWords(row), row.origin].filter(Boolean).join(" · ")}</span></span>
      </div>
      <div className="connector-detail-actions">
        {repairs.map((action) => <button key={action} type="button" className={action.startsWith("store:") ? undefined : "primary"} disabled={actions.isBusy}
          aria-label={repairLabel(action, row.name)} onClick={() => actions.fix(row.project, row.connection, action)}>{repairWords(action)}</button>)}
        {row.grant && grantButton(row, nameOf(row.task))}
        {refresh && <button type="button" className="connector-refresh" disabled={row.isChecking} aria-label={"Refresh " + row.name} onClick={() => actions.refresh(refresh)}><Icon name="refresh" />Refresh</button>}
      </div>
    </header>
    <dl className="connector-fields">
      <div><dt>Status</dt><dd>{statusText(row)}</dd></div>
    </dl>
    <section className="connector-card" aria-label="Details">
      <h4>Details</h4>
      <dl className="connector-fields is-two">
        {detailFields(row, now).map((field) => <div key={field.label}><dt>{field.label}</dt><dd>
          {field.isCopyable ? <><code>{field.value}</code><button type="button" className="connector-copy" aria-label={"Copy " + field.label} onClick={() => copy(field.value)}><Icon name={copied === field.value ? "check" : "copy"} /></button></> : field.value}
        </dd></div>)}
        {row.credentials.length > 0 && <div><dt>Credential names</dt><dd>
          <ul className="connector-credentials" aria-label={"Credential names of " + row.name}>
            {row.credentials.map((credential) => <li key={credential.name} className={credential.isResolved ? undefined : "is-missing"}><code>{credential.name}</code>{credential.isResolved ? "Set" : "Not set"}</li>)}
          </ul>
        </dd></div>}
        {row.tools.length > 0 && <div><dt>Tools</dt><dd>
          <span aria-label={"Tools of " + row.name}>{tools.map((tool) => toolWords(tool, row.name)).join(", ")}</span>
          {row.tools.length > SHOWN_TOOLS && !isAllTools && <button type="button" className="connector-show-all" onClick={() => setIsAllTools(true)}>Show all {row.tools.length}</button>}
        </dd></div>}
      </dl>
    </section>
    {goblins.length > 0 && <section className="connector-card" aria-label="Goblins">
      <h4>Goblins</h4>
      <ul className="connector-rows">
        {goblins.map((each) => <li key={each.key} className="connector-row">
          <Avatar persona={personaOf(each.task)} small />
          <span className="connector-row-text"><strong>{nameOf(each.task)}</strong><span className={"connector-quiet is-" + (each.grant === "revoke" ? "verified" : "quiet")}>
            {each.grant === "revoke" && <i className="connector-dot" aria-hidden="true" />}<span>{each.grant === "revoke" ? "Has it" : "Not given"}</span></span></span>
          {grantButton(each, nameOf(each.task))}
        </li>)}
      </ul>
    </section>}
    {isRemovable(row) && <footer className="connector-detail-foot">
      <button type="button" className="connector-remove" disabled={actions.isBusy} aria-label={"Remove " + row.name + ", " + row.origin} onClick={() => onRemove(row)}><Icon name="trash" />Remove</button>
    </footer>}
  </article>;
}

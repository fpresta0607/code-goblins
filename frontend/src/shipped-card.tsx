import { useState, type ReactNode } from "react";
import type { Shipped } from "./types";
import { Disclosure } from "./Disclosure";
import { Icon } from "./Icon";
import { safeGitHubLink } from "./people";
import "./shipped-card.css";

// The lines of a card shown before Show more opens the rest.
const SHOWN = 5;

const plural = (count: number, word: string) => count + " " + word + (count === 1 ? "" : "s");

// When the card says it landed: the time of day alone for today, with the day
// before it for another. The clock is the 24-hour one the Overlord approved.
function when(timestamp: string, now: number): string {
  const at = new Date(timestamp);
  const time = at.toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit" });
  const isToday = at.toDateString() === new Date(now).toDateString();
  return isToday ? "at " + time : at.toLocaleDateString("en-GB", { day: "numeric", month: "short" }) + " at " + time;
}

// One landing, in plain words: which project, what changed for the people who
// use it, and whether it is live. A pull request's number and the commit show
// only under Technical details. It needs no answer, so its one action is Got
// it, which closes it to History: a card he has seen is drawn without it.
export function ShippedCard({ shipped, now, connected = true, isClearing = false, onClear, pager }: {
  shipped: Shipped; now: number; connected?: boolean; isClearing?: boolean; onClear?: () => void; pager?: ReactNode;
}) {
  const [isExpanded, setExpanded] = useState(false);
  const changes = shipped.changes.filter((change) => !change.behind);
  const behind = shipped.changes.length - changes.length;
  const shown = isExpanded ? changes : changes.slice(0, SHOWN);
  const address = shipped.live === "live" && URL.canParse(shipped.address) && new URL(shipped.address).protocol === "https:" ? new URL(shipped.address) : null;
  const heading = "shipped-" + shipped.id;
  return <article className="question-card shipped-card" aria-labelledby={heading}>
    <p className="asker">
      <span className="shipped-mark" aria-hidden="true"><Icon name="check" /></span>
      <span className="shipped-source"><strong>{shipped.project}</strong> · {shipped.follows ? "live" : "merged"} {when(shipped.created_at, now)}</span>
    </p>
    <h3 id={heading} tabIndex={-1}>{shipped.title}</h3>
    <p className={"shipped-status " + shipped.tone}>{shipped.status}</p>
    {shipped.why && <p className="shipped-why">{shipped.why}</p>}
    {changes.length > 0 && <ul className="shipped-changes">{shown.map((change) => <li key={change.number}>{change.line}</li>)}</ul>}
    {changes.length > shown.length && <button type="button" className="text-button shipped-more" onClick={() => setExpanded(true)}>Show {changes.length - shown.length} more</button>}
    {behind > 0 && changes.length > 0 && <p className="shipped-behind">Behind the scenes: {plural(behind, "change")} to tests, docs or tooling.</p>}
    <Disclosure title="Technical details" kind="disclosure-line">
      <ul className="shipped-details">
        {shipped.details.map((line) => <li key={line}>{line}</li>)}
        <li className="shipped-pulls">Pull requests {shipped.changes.map((change) => {
          const link = safeGitHubLink(change.url);
          return link ? <a key={change.number} href={link} target="_blank" rel="noreferrer">#{change.number}</a> : <span key={change.number}>#{change.number}</span>;
        })}</li>
      </ul>
    </Disclosure>
    <div className="card-actions">
      {pager}
      {onClear && <button type="button" className={address ? "" : "primary"} disabled={!connected || isClearing} onClick={onClear}>Got it</button>}
      {address && <a className="primary button-link open-page" href={shipped.address} target="_blank" rel="noreferrer"><Icon name="external" />Open {address.host}</a>}
    </div>
  </article>;
}

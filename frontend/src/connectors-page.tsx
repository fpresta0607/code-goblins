import { useEffect, useMemo, useRef, useState } from "react";
import { message } from "./api";
import { ago, type BrowserLogin } from "./browser-logins";
import { ClickFeedback } from "./click-feedback";
import { useNow } from "./clock";
import { ConnectorAllView } from "./connector-all-view";
import { ConnectorDetailView } from "./connector-detail-view";
import { ConnectorDiscoverView } from "./connector-discover-view";
import { ConnectorGoblinView } from "./connector-goblin-view";
import { ConnectorLookView } from "./connector-look-view";
import { ConnectorPcView } from "./connector-pc-view";
import { backTo, HOME, placeKey, placeTitle, type Place } from "./connector-place";
import { ConnectorProjectView } from "./connector-project-view";
import { ConnectorProjectsView } from "./connector-projects-view";
import { removePlan } from "./connector-remove";
import { accountChoices, accountName, allRows, inAccount, oldestCheck, type ConnectorRow } from "./connector-rows";
import { ConnectorSearchView } from "./connector-search-view";
import { isAnyChecking } from "./connector-snapshot";
import { ConnectorTree } from "./connector-tree";
import type { ConnectorViewProps } from "./connector-view-props";
import { ConnectorYoursView } from "./connector-yours-view";
import { ForgetLoginDialog } from "./forget-login-dialog";
import { Icon } from "./Icon";
import { LoadingLine } from "./loading-line";
import { Notice } from "./notice";
import { RemoveConnectorDialog } from "./remove-connector-dialog";
import { goblinName } from "./task-words";
import type { Snapshot } from "./types";
import { useConnectors } from "./use-connectors";
import { personaFor } from "./workflow";
import "./connectors-page.css";

// The view a removal falls back to for focus once it took away the row it
// came from.
const VIEW_ID = "connectors-view";

// The places whose view has no head of its own, which the page titles.
const TITLED_HERE = new Set<Place["kind"]>(["all", "discover"]);

// The Connectors page (#3021, after the tree of #3010 and the drill-down of
// #2902), laid out as the connector pages of Claude, Cursor and Codex are: a
// search box and Add at its head, then each connector as one row of its
// logo, its name and one quiet line, its details behind it in a detail view.
// A switch under it narrows the page to one harness or account, such as
// Claude, Codex or the OpenRouter keys, and goblins wear the board's pictures.
// Where the page is wide the places connectors live stay at its left; on a
// phone the list is the home and each place opens as its own page. The page
// and its search open from the saved snapshot at once and start nothing. It
// opens at start, as Discover from a chat's Add connectors (#3200).
export function ConnectorsPage({ snapshot, start = HOME, onRepair }: { snapshot: Snapshot; start?: Place; onRepair: (key: string) => void }) {
  const running = useMemo(() => snapshot.tasks.filter((task) => task.generation && !task.archived), [snapshot.tasks]);
  const { view, isUnreadable, isCapped, feedback, repair, actions, readAgain } = useConnectors(running, snapshot.runs || [], snapshot.instance, onRepair);
  const [place, setPlace] = useState<Place>(start);
  const [search, setSearch] = useState("");
  const [forgetting, setForgetting] = useState<{ login: BrowserLogin; project: string; task: string; generation: string }>();
  const [removing, setRemoving] = useState<ConnectorRow>();
  const [removeError, setRemoveError] = useState("");
  const [isRemoving, setIsRemoving] = useState(false);
  const now = useNow(60_000);
  const names = useMemo(() => new Map(snapshot.tasks.map((task) => [task.id, goblinName(task)])), [snapshot.tasks]);
  const nameOf = (task: string) => names.get(task) ?? task;
  const personaOf = (task: string) => personaFor(snapshot.tasks.find((each) => each.id === task));
  const every = useMemo(() => view ? allRows(view, (task) => names.get(task) ?? task) : [], [view, names]);
  const [account, setAccount] = useState("");
  const accounts = accountChoices(every);
  const shownAccount = accounts.includes(account) ? account : "";
  const rows = inAccount(every, shownAccount);
  // Going back lands the keyboard on the row or node the way down was taken
  // from, and going down lands it on the view, so it is never left on what
  // went away.
  const region = useRef<HTMLElement>(null);
  const [arrival, setArrival] = useState<string>();
  const goblinProject = place.kind === "goblin" ? view?.goblins.find((each) => each.task === place.task)?.project ?? "" : "";
  const back = backTo(place, goblinProject);
  const go = (next: Place, isBack = false) => {
    setArrival(isBack ? placeKey(place) : "");
    // Discover narrows its own list by the search, so a search goes on there.
    if (next.kind !== "discover") setSearch("");
    setPlace(next);
  };
  useEffect(() => {
    if (arrival === undefined) return;
    const shown = [...document.querySelectorAll<HTMLElement>(".connectors-page [data-place]")].filter((element) => element.getClientRects().length > 0);
    const from = arrival ? shown.find((element) => element.dataset.place === arrival) : undefined;
    (from?.querySelector<HTMLElement>(".connector-open") ?? from ?? region.current)?.focus();
  }, [place, arrival]);
  const here = place.kind === "home" ? { kind: "all" } as const : place;
  const openRow = (row: ConnectorRow) => go(row.isPlace ? row.place : { kind: "connector", key: row.key, from: place });
  const detail = place.kind === "connector" ? every.find((row) => row.key === place.key) : undefined;
  const isDiscover = place.kind === "discover";
  const isSearching = search.trim() !== "" && !isDiscover;
  // The question goes with the goblin it would act through: one that restarted
  // or left is not asked about.
  const forgotten = forgetting && view?.goblins.some((each) => each.task === forgetting.task && each.generation === forgetting.generation) ? forgetting : undefined;
  const oldest = view ? oldestCheck(view) : "";
  const status = !view ? ""
    : isCapped ? "Still checking." : isAnyChecking(view) ? "Rechecking in the background..."
    : oldest ? "Checked " + ago(oldest, now) : "Nothing has been checked yet";
  const closeRemove = () => { setRemoving(undefined); setRemoveError(""); };
  const remove = async (row: ConnectorRow) => {
    setIsRemoving(true);
    try {
      await actions.remove(row);
      closeRemove();
      if (place.kind === "connector" && back) go(back);
    } catch (refusal: unknown) {
      setRemoveError(message(refusal));
    } finally { setIsRemoving(false); }
  };
  const plan = removing && removePlan(removing);
  const props = view && { snapshot: view, rows, now, actions, nameOf, personaOf, onOpen: (next: Place) => go(next), onRow: openRow, onRemove: (row: ConnectorRow) => { setRemoveError(""); setRemoving(row); } } satisfies ConnectorViewProps;
  const title = isSearching ? "Search" : placeTitle(here, nameOf);
  return <div className="connectors-page">
    <header className="connectors-head">
      <h2>Connectors</h2>
      <label className="connectors-search"><Icon name="search" /><input type="search" value={search} placeholder="Search connectors" aria-label="Search connectors" onChange={(event) => setSearch(event.currentTarget.value)} /></label>
      <button type="button" className="connectors-add" onClick={() => go({ kind: "discover" })}>Add</button>
      {!view && !isUnreadable ? <LoadingLine text="Reading the saved copy" className="connectors-status" />
        : <p className="connectors-status" role="status">{status}{isCapped && <button type="button" onClick={readAgain}>Read again</button>}</p>}
    </header>
    <ClickFeedback text={feedback} />
    {isUnreadable && <Notice tone="warning">Connectors unavailable</Notice>}
    {repair.notice && <div className="connector-notice">
      <p role="status">{repair.notice}</p>
      {repair.runId && <button type="button" onClick={() => onRepair("run:" + repair.runId)}>Open repair card</button>}
      {repair.signIn && <a href={repair.signIn} target="_blank" rel="noreferrer" onClick={() => actions.expectSignIn(repair.project)}>Open sign-in</a>}
    </div>}
    {props && <div className="connectors-split">
      <div className="connectors-split-tree"><ConnectorTree snapshot={props.snapshot} rows={rows} nameOf={nameOf} personaOf={personaOf} place={place} onOpen={(next) => go(next)} /></div>
      <div className="connectors-split-place">
        {!isSearching && back && <button type="button" className="connector-back" onClick={() => go(back, true)}><Icon name="back" />{placeTitle(back, nameOf)}</button>}
        {accounts.length > 0 && !isDiscover && place.kind !== "connector" && <div className="connector-switch" role="group" aria-label="Harness or account">
          {["", ...accounts].map((each) => <button key={each} type="button" aria-pressed={shownAccount === each} onClick={() => setAccount(each)}>{each ? accountName(each) : "All"}</button>)}
        </div>}
        <section ref={region} id={VIEW_ID} className="connector-view" aria-label={(place.kind === "connector" && detail ? detail.name : title) + " view"} tabIndex={-1}>
          {(isSearching || TITLED_HERE.has(here.kind)) && <div className={"connector-place-head" + (place.kind === "home" && !isSearching ? " is-home" : "")}><h3>{title}</h3></div>}
          {isSearching ? <ConnectorSearchView {...props} search={search} />
            : place.kind === "connector" ? detail ? <ConnectorDetailView row={detail} rows={every} now={now} actions={actions} nameOf={nameOf} personaOf={personaOf} onRemove={props.onRemove} />
              : <p className="connector-empty">This connector is no longer listed.</p>
            : place.kind === "pc" ? <ConnectorPcView {...props} />
            : place.kind === "yours" ? <ConnectorYoursView {...props} />
            : place.kind === "projects" ? <ConnectorProjectsView {...props} />
            : place.kind === "project" ? <ConnectorProjectView {...props} project={place.project} onForget={(login, project) => {
              const actor = view?.goblins.find((each) => each.project === project);
              if (actor) setForgetting({ login, project, task: actor.task, generation: actor.generation });
            }} />
            : place.kind === "goblin" ? <ConnectorGoblinView {...props} task={place.task} />
            : place.kind === "look" ? <ConnectorLookView {...props} />
            : isDiscover ? <ConnectorDiscoverView {...props} rows={every} search={search} fallbackFocus={VIEW_ID} />
            : <ConnectorAllView {...props} account={shownAccount && accountName(shownAccount)} />}
        </section>
      </div>
    </div>}
    {removing && plan && <RemoveConnectorDialog name={removing.name} origin={removing.origin} words={plan.words} canRemove={plan.canRemove} error={removeError} isRemoving={isRemoving} fallbackFocus={VIEW_ID}
      onCancel={closeRemove} onRemove={() => void remove(removing)} />}
    {forgotten && <ForgetLoginDialog login={forgotten.login} onCancel={() => setForgetting(undefined)} onForget={() => { setForgetting(undefined); actions.endLogin(forgotten.project, forgotten.login.id, "forget"); }} />}
  </div>;
}

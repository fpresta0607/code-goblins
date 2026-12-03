import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { message, request, useResource } from "./api";
import { Avatar } from "./Avatar";
import { Icon, type IconName } from "./Icon";
import { devDriveOffer } from "./dev-drive-offer";
import { startState } from "./firstRunStart";
import { object, parseSetup, type DevDriveView, type SignIn } from "./types";
import { ClickFeedback, useClickFeedback } from "./click-feedback";
import { linkedText } from "./messageText";
import { LoadingLine } from "./loading-line";

const AGENT_ICONS: Record<string, IconName> = { claude: "claude", codex: "codex", pi: "pi" };
// What the page says of an installed agent's sign-in, as its own status
// command said it, and how it marks it; an answer it did not give is neither.
const SIGN_IN: Record<SignIn, { text: string; icon: IconName; tone: string }> = {
  signed_in: { text: "Signed in", icon: "check", tone: "yes" },
  signed_out: { text: "Not signed in", icon: "close", tone: "no" },
  unknown: { text: "Sign-in unknown", icon: "question", tone: "" },
};

// FirstRun is the page the board's root shows while no CEO runs. It shows as
// done what the terminal quick start already knows, the home the CEO starts
// in and the agent it remembered, offers the agents as one row of icon tabs,
// and Start starts the CEO in the home and hands over to its terminal. It
// asks for no project: the CEO works across every project from its home. The
// projects folder, where goblins find a project by its name, is his to enter
// or leave. A quiet link shows the board without a CEO, so goblins at work
// stay in view. Once, it offers a Dev Drive, opt-in, or says in one line why
// this machine can have none; Start keeps the answer.
export function FirstRun({ instance, devDrive, onStarting, onStarted, onBoard }: { instance: string; devDrive?: DevDriveView; onStarting: () => void; onStarted: () => void; onBoard: () => void }) {
  // typed is what the Overlord typed in the field, which shows the recorded
  // folder until he types; asked is the folder last looked at, and null,
  // which an empty Look goes back to, opens on the recorded one.
  const [typed, setTyped] = useState<string | null>(null);
  const [asked, setAsked] = useState<string | null>(null);
  const [picked, setPicked] = useState("");
  const [starting, setStarting] = useState(false);
  const [isChoosingFolder, setIsChoosingFolder] = useState(false);
  const folderRequest = useRef<AbortController | null>(null);
  useEffect(() => () => folderRequest.current?.abort(), []);
  const [failure, setFailure] = useClickFeedback();
  const [folderFeedback, showFolderFeedback] = useClickFeedback();
  const [wantsDevDrive, setWantsDevDrive] = useState(false);
  const offer = devDriveOffer(devDrive);
  const setup = useResource("/api/setup?root=" + encodeURIComponent(asked ?? ""), parseSetup);
  const problem = setup.data?.problem || "";
  useEffect(() => { if (problem) showFolderFeedback(problem); }, [problem, showFolderFeedback]);
  const folder = typed ?? setup.data?.projects_root ?? "";
  if (setup.error) return <section className="first-run"><button onClick={setup.reload}><Icon name="refresh" />Try again</button></section>;
  if (!setup.data) return <section className="first-run"><LoadingLine text="Reading this machine" isCentered /></section>;
  const data = setup.data;
  if (data.ceo_runs) return <section className="first-run" aria-labelledby="first-run-title">
    <header className="first-run-head"><Avatar persona="ceo" /><div><h2 id="first-run-title">The CEO is running</h2><p className="muted">Open its terminal to talk to it.</p></div></header>
    <div className="first-run-actions"><span /><button className="primary" onClick={onStarted}><Icon name="terminal" />Open the CEO's terminal</button></div>
  </section>;
  const { agent, blocked } = startState(data, picked, asked !== null);
  const shown = data.agents.find((each) => each.id === agent);
  const remembered = data.agents.find((each) => each.id === data.agent);
  const chooseFolder = async () => {
    if (isChoosingFolder) return;
    const controller = new AbortController();
    folderRequest.current = controller;
    setIsChoosingFolder(true);
    showFolderFeedback("");
    try {
      const selected = object(await request("/api/setup/folder", controller.signal, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": instance }, body: JSON.stringify({ root: folder.trim() }) }));
      if (typeof selected.root !== "string") throw new Error("The folder picker returned no selection result.");
      if (selected.root) {
        setTyped(selected.root);
        setAsked(selected.root);
      }
    } catch (error) {
      if (!controller.signal.aborted) showFolderFeedback(message(error));
    } finally {
      folderRequest.current = null;
      setIsChoosingFolder(false);
    }
  };
  const start = async () => {
    onStarting();
    setStarting(true);
    setFailure("");
    try {
      // The Dev Drive answer is kept first: ticked asks for its first
      // Command Center item, and either answer, the plain line included,
      // ends the offer.
      if (offer) await request("/api/dev-drive", undefined, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": instance }, body: JSON.stringify({ want: offer === "offer" && wantsDevDrive }) });
      // A folder is sent only once he has looked at one: the CEO starts
      // without it, and the recorded folder stays as it is.
      await request("/api/setup/start", undefined, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": instance }, body: JSON.stringify({ root: asked === null ? "" : data.projects_root, agent }) });
      onStarted();
    } catch (error) {
      setFailure(message(error));
      setup.reload();
    } finally {
      setStarting(false);
    }
  };
  const move = (event: KeyboardEvent<HTMLDivElement>) => {
    const step = event.key === "ArrowRight" ? 1 : event.key === "ArrowLeft" ? -1 : 0;
    if (!step || !data.agents.length) return;
    event.preventDefault();
    const next = data.agents[(data.agents.findIndex((each) => each.id === agent) + step + data.agents.length) % data.agents.length];
    setPicked(next.id);
    document.getElementById("agent-tab-" + next.id)?.focus();
  };
  return <section className="first-run" aria-labelledby="first-run-title">
    <header className="first-run-head"><Avatar persona="ceo" /><div><h2 id="first-run-title">Start Code Goblins</h2><p className="muted">Start the CEO. It opens in the board's terminal and works across every project from its home.</p></div></header>
    <ul className="first-run-done" aria-label="Already set up">
      <li><Icon name="check" /><strong>Home</strong><span className="first-run-path">{data.home}</span></li>
      {remembered && <li><Icon name="check" /><strong>Agent</strong><span>{remembered.name}, remembered for this home</span></li>}
    </ul>
    <div className="first-run-step">
      <span className="first-run-label" id="agent-label">Agent</span>
      <div className="agent-tabs" role="tablist" aria-labelledby="agent-label" onKeyDown={move}>
        {data.agents.map((each) => <button key={each.id} type="button" role="tab" id={"agent-tab-" + each.id} className="agent-tab" aria-selected={each.id === agent} aria-controls="agent-panel" tabIndex={each.id === agent ? 0 : -1} onClick={() => setPicked(each.id)}>
          <Icon name={AGENT_ICONS[each.id] || "sparkle"} />
          <span>{each.name}</span>
          {each.recommended && <span className="agent-recommended">Recommended</span>}
        </button>)}
      </div>
      {shown && <div className="agent-panel" role="tabpanel" id="agent-panel" aria-labelledby={"agent-tab-" + shown.id}>
        <span className="agent-state">
          <span className={shown.installed ? "yes" : "no"}><Icon name={shown.installed ? "check" : "close"} />{shown.installed ? "Installed" : "Not installed"}</span>
          {shown.installed && <span className={SIGN_IN[shown.sign_in].tone}><Icon name={SIGN_IN[shown.sign_in].icon} />{SIGN_IN[shown.sign_in].text}</span>}
        </span>
        {shown.note && <span className="agent-note">{linkedText(shown.note)}</span>}
        {shown.reason && <small>{linkedText(shown.reason)}</small>}
      </div>}
    </div>
    <form className="first-run-step" onSubmit={(event) => { event.preventDefault(); setAsked(folder.trim() || null); }}>
      <label htmlFor="projects-folder">Projects folder <span className="muted">(optional)</span></label>
      <div className="first-run-folder">
        <input id="projects-folder" value={folder} onChange={(event) => setTyped(event.target.value)} placeholder="C:\dev" spellCheck={false} autoComplete="off" disabled={isChoosingFolder} />
        <button type="button" aria-label="Choose folder" disabled={isChoosingFolder} onClick={() => void chooseFolder()}><Icon name="folder" /></button>
        <button type="submit" disabled={isChoosingFolder}>Look</button>
      </div>
      <ClickFeedback text={folderFeedback} />
      {!data.problem && <p className="muted">{data.checkouts.length ? `Goblins find ${data.checkouts.length === 1 ? "1 project" : data.checkouts.length + " projects"} here by name: ${data.checkouts.join(", ")}.` : "The folder that holds your git checkouts, where goblins find a project by its name."}</p>}
    </form>
    {offer === "offer" && devDrive && <div className="first-run-step">
      <label className="first-run-choice"><input type="checkbox" checked={wantsDevDrive} onChange={(event) => setWantsDevDrive(event.target.checked)} />Put the goblins' working copies and caches on a Dev Drive <span className="muted">(optional)</span></label>
      <p className="muted">{devDrive.explain} Each step that needs you comes to the Command Center as its own item.</p>
    </div>}
    {offer === "unavailable" && devDrive && <p className="muted">Dev Drive: {devDrive.line}.</p>}
    <div className="first-run-actions">
      <span className="muted">{blocked}</span>
      <button className="primary" disabled={!!blocked || starting || isChoosingFolder} onClick={start}><Icon name="play" />{starting ? "Starting the CEO…" : "Start the CEO"}</button>
      <ClickFeedback text={failure} />
    </div>
    <button type="button" className="quiet-link" onClick={onBoard}>Open the board without a CEO</button>
  </section>;
}

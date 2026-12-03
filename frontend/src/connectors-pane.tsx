import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type RefObject } from "react";
import { ClickFeedback } from "./click-feedback";
import { useNow } from "./clock";
import { ceoPicks, goblinPicks, SEARCH_PAST, searchPicks, type ConnectorPick } from "./connector-picks";
import type { Place } from "./connector-place";
import { ConnectorRow } from "./connector-row";
import { allRows, ceoRows, countWords } from "./connector-rows";
import { HarnessMark } from "./harness-mark";
import { Icon } from "./Icon";
import { TOUCH_SCREEN } from "./small-screen";
import type { Snapshot, Task } from "./types";
import { useConnectors } from "./use-connectors";
import "./afk.css";
import "./connectors-page.css";
import "./connectors-pane.css";

// How long a press on the CEO's switch waits for its session's record to say
// the server went on or off before the row shows what the record says, and
// how often it reads the record again meanwhile, since Claude Code takes the
// typed line a moment after it arrives.
const PRESS_WAIT_MS = 30_000;
const PRESS_READ_MS = 2_000;

// The pane starts no repair run, so it has no run's card to open.
const NO_REPAIR = () => undefined;

// Discover, the Connectors tab's list of well-known servers, where Add
// connectors opens it.
const DISCOVER: Place = { kind: "discover" };

// ConnectorsPane is Modern Chat's one place to pick a session's MCP servers
// and connectors (#3200), opened from the plug in the box and by /mcp, in
// place of the harness's own text menu. It reads the one snapshot the
// Connectors tab reads, so a change made in either shows in the other, and
// lists the session's servers as that tab's page of a goblin does, each its
// row from the tab, the whole row one switch, with a search over them once
// they are more than eight. A goblin's switch gives the server or takes it
// back as goblins auth grant and revoke do, which its harness takes up at its
// next terminal, and the pane says so; the CEO's types /mcp enable or /mcp
// disable into its own Claude Code, which turns the server on or off at once
// for the CEO's home alone, in its own per-project list, never a checked-in
// file, and never removes a server. A server that failed reads Failed with
// its reason whole, and its Reconnect types Claude Code's own /mcp reconnect
// into that session's terminal. A server reads On only while the session's
// own record says it loaded. Names and states only: the snapshot holds no
// value of any server's env or header.
export function ConnectorsPane({ snapshot, task, name, harness, canType, control, onLine, onConnectors, onClose }: {
  snapshot: Snapshot; task?: Task; name: string; harness: string;
  // canType is whether the session's terminal runs and is idle, so it takes a
  // typed line now.
  canType: boolean;
  control: RefObject<HTMLButtonElement | null>;
  // onLine types one line into the session's terminal and says whether it went.
  onLine: (line: string) => boolean; onConnectors: (start?: Place) => void; onClose: () => void;
}) {
  const pane = useRef<HTMLDivElement>(null);
  const running = useMemo(() => snapshot.tasks.filter((each) => each.generation && !each.archived), [snapshot.tasks]);
  const { view, isUnreadable, feedback, actions } = useConnectors(running, snapshot.runs || [], snapshot.instance, NO_REPAIR);
  const now = useNow(60_000);
  const goblin = task ? view?.goblins.find((each) => each.task === task.id) : undefined;
  const sections = !view ? [] : task ? goblin ? goblinPicks(allRows(view, (id) => id), task.id, goblin.project) : [] : ceoPicks(ceoRows(view));
  const total = sections.reduce((count, section) => count + section.picks.length, 0);
  const isSearchable = total > SEARCH_PAST;
  const [search, setSearch] = useState("");
  const shown = isSearchable ? searchPicks(sections, search) : sections;
  // The CEO's press waits on its session: its row spins, and the pane reads
  // the record again, until the record says the server moved, or
  // PRESS_WAIT_MS passes.
  const [pressed, setPressed] = useState<{ connection: string; wasOn: boolean }>();
  const hasMoved = !!pressed && sections.some((section) => section.picks.some((pick) => pick.connection === pressed.connection && pick.isOn !== pressed.wasOn));
  const waitsOn = pressed && !hasMoved ? pressed.connection : undefined;
  const latestRefresh = useRef(actions.refresh);
  useEffect(() => { latestRefresh.current = actions.refresh; });
  useEffect(() => {
    if (!pressed || hasMoved) return;
    const reads = setInterval(() => latestRefresh.current({ level: "ceo", scope: "" }), PRESS_READ_MS);
    const timer = setTimeout(() => setPressed(undefined), PRESS_WAIT_MS);
    return () => { clearInterval(reads); clearTimeout(timer); };
  }, [pressed, hasMoved]);
  // The servers whose Reconnect went to the session's terminal while the
  // pane is open. Its record says how that went at its next turn, when
  // Claude Code next writes which servers it has.
  const [reconnected, setReconnected] = useState<string[]>([]);
  // The pane takes the keyboard as it opens, on its first switch, or on
  // itself while it reads. A search that tops the list once it is read takes
  // the keyboard from the pane where keys type, never on a touch screen,
  // whose keyboard would cover the list. The arrows move from the search to
  // each switch and round.
  useEffect(() => {
    (pane.current?.querySelector<HTMLElement>("[role=switch]:not(:disabled)") ?? pane.current)?.focus({ preventScroll: true });
  }, []);
  useEffect(() => {
    if (isSearchable && document.activeElement === pane.current && !matchMedia(TOUCH_SCREEN).matches) pane.current?.querySelector<HTMLElement>(".connectors-search input")?.focus({ preventScroll: true });
  }, [isSearchable]);
  useEffect(() => {
    const away = (event: PointerEvent) => {
      const target = event.target as Node;
      if (!pane.current?.contains(target) && !control.current?.contains(target)) onClose();
    };
    document.addEventListener("pointerdown", away);
    return () => document.removeEventListener("pointerdown", away);
  }, [control, onClose]);
  const press = (pick: ConnectorPick) => {
    if (pick.press === "grant" || pick.press === "revoke") {
      if (task) actions.grant(task.id, pick.connection, pick.press === "grant");
    } else if (pick.press && onLine("/mcp " + pick.press + " " + pick.connection)) {
      setPressed({ connection: pick.connection, wasOn: pick.isOn });
      actions.refresh({ level: "ceo", scope: "" });
    }
  };
  const reconnect = (server: string) => {
    if (onLine("/mcp reconnect " + server)) setReconnected((prior) => [...prior, server]);
  };
  const keys = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
    const stops = Array.from(pane.current?.querySelectorAll<HTMLElement>(".connectors-search input, [role=switch]:not(:disabled)") ?? []);
    const at = stops.indexOf(document.activeElement as HTMLElement);
    stops[(at + (event.key === "ArrowDown" ? 1 : -1) + stops.length) % stops.length]?.focus();
    event.preventDefault();
  };
  const first = name.split(" - ")[0];
  // Only Claude Code's /mcp turns a server on or off or reconnects it, so a
  // CEO on another harness has its servers listed with no switch to press.
  const isPressable = !!task || canType && harness === "claude";
  const canReconnect = canType && harness === "claude";
  const note = isUnreadable ? "The board could not read the connectors."
    : !view ? "Reading the connectors…"
    : task ? goblin ? goblin.note : first + " is not running."
    : view.ceo ? view.ceo.note : "The board has not read the CEO's session yet.";
  const hasFixed = sections.some((section) => section.picks.some((pick) => !pick.press));
  const hasFailed = sections.some((section) => section.picks.some((pick) => pick.row.group === "failed"));
  const foot = task ? ["A change reaches " + first + " at its next terminal.", hasFixed && goblin ? "Dimmed ones come with every goblin of " + goblin.project + "." : "", hasFailed && !canType ? "Reconnect works while " + first + "'s terminal is idle." : ""].filter(Boolean).join(" ")
    : harness !== "claude" ? "Only a CEO on Claude Code turns a server on or off from here."
    : canType ? "A change applies in the CEO's session at once, for its home alone." + (hasFixed ? " Dimmed ones turn on or off in its terminal's own /mcp." : "")
    : "The CEO's terminal takes a change only while it runs and is idle.";
  // The ways to the Connectors tab close the list, as the last rows of the
  // connector menus of other chat apps do: Add connectors opens it at
  // Discover, and Manage connectors at its start.
  return <div ref={pane} className="popup-surface connectors-pane" role="dialog" aria-label={"Connectors of " + name} tabIndex={-1} onKeyDown={keys}>
    <p className="engine-pane-title"><HarnessMark harness={harness} />Connectors</p>
    {note && <p className="connectors-pane-note" role="status">{note}</p>}
    {isSearchable && <label className="connectors-search"><Icon name="search" /><input type="search" value={search} placeholder={"Search " + countWords(total, "server")} aria-label="Search connectors" onChange={(event) => setSearch(event.currentTarget.value)} /></label>}
    {shown.map((section) => <section key={section.title} className="connector-section" aria-label={section.title}>
      <div className="connector-section-head"><h3>{section.title}</h3></div>
      <ul className="connector-rows">
        {section.picks.map((pick) => {
          const isSent = reconnected.includes(pick.row.logoName);
          return <ConnectorRow key={pick.row.key} row={pick.row} now={now} actions={actions} said={pick.said} reason={pick.reason} onOpen={() => press(pick)}
            toggle={{ isOn: pick.isOn, isBusy: waitsOn === pick.connection, isDisabled: !isPressable || !pick.press || actions.isBusy || !!waitsOn, label: pick.row.name }}
            trailing={pick.row.group === "failed" && harness === "claude" && <button type="button" className="connector-reconnect" aria-label={(isSent ? "Reconnect sent for " : "Reconnect ") + pick.row.name}
              disabled={!canReconnect || isSent} onClick={() => reconnect(pick.row.logoName)}>{isSent ? "Sent" : "Reconnect"}</button>} />;
        })}
      </ul>
    </section>)}
    {isSearchable && shown.length === 0 && <p className="connectors-pane-note" role="status">{"No server matches “" + search.trim() + "”."}</p>}
    <ClickFeedback text={feedback} />
    {sections.length > 0 && <p className="connectors-pane-foot">{foot}</p>}
    <div className="connectors-pane-ways">
      <button type="button" onClick={() => { onClose(); onConnectors(DISCOVER); }}><Icon name="plus" />Add connectors</button>
      <button type="button" onClick={() => { onClose(); onConnectors(); }}>Manage connectors<Icon name="next" /></button>
    </div>
  </div>;
}

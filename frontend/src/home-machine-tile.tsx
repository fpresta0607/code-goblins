import { Suspense, useEffect, useState, type ReactNode } from "react";
import { message, request } from "./api";
import { boardPage } from "./board-page";
import { ClickFeedback, useClickFeedback } from "./click-feedback";
import { Icon } from "./Icon";
import { LoadingLine } from "./loading-line";
import { array, object, string } from "./types";

// The terminal loads xterm, so it arrives the first time one is shown.
const HostTerminal = boardPage(() => import("./HostTerminal").then((module) => module.HostTerminal), "terminals");

// parseMachineNames reads the names of his other machines a terminal opens
// on: those his tailnet lists online, which only his own boards are told.
export function parseMachineNames(value: unknown): string[] {
  return array(object(value).machines).map(string);
}

// machineTerminal asks the board to open or end its terminal on machine.
function machineTerminal(action: "open" | "close", machine: string, instance: string, signal?: AbortSignal) {
  return request("/api/machine-terminals/" + action, signal, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": instance }, body: JSON.stringify({ machine }) });
}

// HomeMachineTile is a real terminal on another of his machines as a tile on
// Home (#3208): the board runs ssh to it over his tailnet and draws that
// terminal as text, so he types in it here as on that machine. It opens as
// the tile shows and goes on running while the tile is hidden or the page
// reloads, and its bar has the machine's name, a dot and Over your tailnet,
// Full screen, and End, which ends the shell there and closes the tile. On a
// phone's width it covers the chat, with a back arrow to the chat in place of
// Full screen. A terminal that could not open says why, with Try again.
export function HomeMachineTile({ machine, instance, connected, isFull, onFull, onClose, back }: {
  machine: string; instance: string; connected: boolean; isFull: boolean; onFull: () => void; onClose: () => void; back?: ReactNode;
}) {
  const [opening, setOpening] = useState<{ isOpen: boolean; failure: string }>({ isOpen: false, failure: "" });
  const [attempt, setAttempt] = useState(0);
  const [isEnding, setEnding] = useState(false);
  const [feedback, showFeedback] = useClickFeedback();
  useEffect(() => {
    const controller = new AbortController();
    machineTerminal("open", machine, instance, controller.signal)
      .then(() => setOpening({ isOpen: true, failure: "" }))
      .catch((error: unknown) => {
        if (!controller.signal.aborted) setOpening({ isOpen: false, failure: message(error) });
      });
    return () => controller.abort();
  }, [machine, instance, attempt]);
  const end = async () => {
    setEnding(true);
    try {
      await machineTerminal("close", machine, instance);
      onClose();
    } catch (error: unknown) {
      showFeedback(message(error));
      setEnding(false);
    }
  };
  return <section className="screen-view tile" aria-label={"Terminal on " + machine}>
    <div className="screen-bar">
      {back}
      <p className="screen-owner"><Icon name="terminal" /><strong>{machine}</strong></p>
      <p className="machine-state"><span className={"screen-dot" + (opening.isOpen && connected ? " live" : "")} aria-hidden="true" />Over your tailnet</p>
      <ClickFeedback text={feedback} />
      {!back && <button type="button" className="tile-tool" aria-label="Full screen" aria-pressed={isFull} data-tip="Full screen" onClick={onFull}><Icon name={isFull ? "restore" : "maximize"} /></button>}
      <button type="button" className="tile-tool" aria-label={"End the terminal on " + machine} data-tip="End" disabled={isEnding} onClick={() => void end()}><Icon name="close" /></button>
    </div>
    <div className="machine-stage">
      {opening.isOpen
        ? <Suspense fallback={<LoadingLine text="Connecting to the terminal" isCentered />}>
          <HostTerminal query={"machine=" + encodeURIComponent(machine)} harness="" label={"Shell on " + machine} reportAs={"the terminal on " + machine} instance={instance} visible={connected} shown focus={1} hasMicrophone={false} />
        </Suspense>
        : opening.failure
          ? <div className="screen-closed" role="status"><p>{opening.failure}</p><button type="button" onClick={() => { setOpening({ isOpen: false, failure: "" }); setAttempt((prior) => prior + 1); }}>Try again</button></div>
          : <LoadingLine text={"Opening a terminal on " + machine} isCentered />}
    </div>
  </section>;
}

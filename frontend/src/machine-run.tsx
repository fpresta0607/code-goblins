import { useEffect, useState } from "react";
import { message, request } from "./api";
import { object, string, type Run } from "./types";
import { ClickFeedback, useClickFeedback } from "./click-feedback";
import { runMark } from "./feedback";
import { isLive } from "./remote-fix";
import { RunTerminal } from "./run-terminal";

// What each run on a machine's row says. Leave asks first, since Code
// Goblins then stops there and does not start again, and Restart since the
// running work there stops after saving its place.
const WORDS = {
  leave: {
    label: "Leave",
    asking: (machine: string) => `Make ${machine} leave this board`,
    ask: (machine: string) => `Code Goblins stops on ${machine}, saving each goblin's place, and does not start there again. ${machine} no longer works for this board.`,
    yes: (machine: string) => `Leave ${machine}`,
    no: (machine: string) => `Keep ${machine}`,
  },
  restart: {
    label: "Restart",
    asking: (machine: string) => `Restart Code Goblins on ${machine}`,
    ask: (machine: string) => `Code Goblins on ${machine} saves each goblin's place for at most a minute, stops, and starts again. ${machine} keeps working for this board.`,
    yes: (machine: string) => `Restart ${machine}`,
    no: () => "Not now",
  },
};

// #3314: Leave and Restart on the row of a machine added by its address, on
// the board on this PC. Each asks first, then runs goblins link leave or
// goblins link restart in a terminal of its own under the row while it runs.
// A machine that left drops out of the list, and a refusal or a run that
// fails says why beside it for a moment, as a Remote access fix does.
export function MachineRun({ action, machine, instance, runs, connected }: { action: "leave" | "restart"; machine: string; instance: string; runs: Run[]; connected: boolean }) {
  const words = WORDS[action];
  const [isAsking, setIsAsking] = useState(false);
  const [isPending, setIsPending] = useState(false);
  const [started, setStarted] = useState("");
  const [feedback, showFeedback] = useClickFeedback();
  const run = runs.find((each) => each.id === started);
  const endedRun = run && run.state !== "ready" && run.state !== "running" ? run : undefined;
  const mark = endedRun ? runMark(endedRun) : undefined;
  const failure = mark?.trouble ? mark.label : "";
  useEffect(() => { if (failure) showFeedback(failure); }, [failure, showFeedback]);
  const live = isLive(run) ? run : undefined;
  const isBusy = isPending || !!live;
  const confirm = async () => {
    setIsPending(true);
    showFeedback("");
    setStarted("");
    try {
      const answer = await request("/api/link/" + action, undefined, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": instance }, body: JSON.stringify({ machine }) });
      setStarted(string(object(answer).run_id));
      setIsAsking(false);
    } catch (error: unknown) { showFeedback(message(error)); }
    finally { setIsPending(false); }
  };
  return <>
    {!isAsking && <button type="button" className="labelled-button" aria-busy={isBusy} disabled={!connected || !instance || isBusy} onClick={() => setIsAsking(true)}>
      {isBusy && <span className="card-start-spinner" aria-hidden="true" />}{words.label}
    </button>}
    {(isAsking || feedback || live?.terminal) && <div className="machine-run">
      {isAsking && <div className="machine-run-ask" role="group" aria-label={words.asking(machine)}>
        <p>{words.ask(machine)}</p>
        <button type="button" className="labelled-button" disabled={isPending} onClick={() => void confirm()}>{words.yes(machine)}</button>
        <button type="button" className="labelled-button" disabled={isPending} onClick={() => setIsAsking(false)}>{words.no(machine)}</button>
      </div>}
      <ClickFeedback text={feedback} />
      {live?.terminal && <RunTerminal run={live} instance={instance} connected={connected} />}
    </div>}
  </>;
}

import { useEffect, useState } from "react";
import { message, request } from "./api";
import { object, string, type Run } from "./types";
import { ClickFeedback, useClickFeedback } from "./click-feedback";
import { runMark } from "./feedback";
import { isLive } from "./remote-fix";
import { RunTerminal } from "./run-terminal";

// #3314: Leave on the row of a machine added by its address, on the board on
// this PC. It asks first, since Code Goblins then stops there and does not
// start again, then runs goblins link leave in a terminal of its own under
// the row while it runs. A machine that left drops out of the list, and a
// refusal or a leave that fails says why beside it for a moment, as a Remote
// access fix does.
export function MachineLeave({ machine, instance, runs, connected }: { machine: string; instance: string; runs: Run[]; connected: boolean }) {
  const [isAsking, setIsAsking] = useState(false);
  const [pending, setPending] = useState(false);
  const [started, setStarted] = useState("");
  const [feedback, showFeedback] = useClickFeedback();
  const leave = runs.find((run) => run.id === started);
  const endedLeave = leave && leave.state !== "ready" && leave.state !== "running" ? leave : undefined;
  const mark = endedLeave ? runMark(endedLeave) : undefined;
  const failure = mark?.trouble ? mark.label : "";
  useEffect(() => { if (failure) showFeedback(failure); }, [failure, showFeedback]);
  const live = isLive(leave) ? leave : undefined;
  const isBusy = pending || !!live;
  const confirm = async () => {
    setPending(true);
    showFeedback("");
    setStarted("");
    try {
      const answer = await request("/api/link/leave", undefined, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": instance }, body: JSON.stringify({ machine }) });
      setStarted(string(object(answer).run_id));
      setIsAsking(false);
    } catch (error: unknown) { showFeedback(message(error)); }
    finally { setPending(false); }
  };
  return <>
    {!isAsking && <button type="button" className="labelled-button" aria-busy={isBusy} disabled={!connected || !instance || isBusy} onClick={() => setIsAsking(true)}>
      {isBusy && <span className="card-start-spinner" aria-hidden="true" />}Leave
    </button>}
    {(isAsking || feedback || live?.terminal) && <div className="machine-leave">
      {isAsking && <div className="machine-leave-ask" role="group" aria-label={`Make ${machine} leave this board`}>
        <p>Code Goblins stops on {machine}, saving each goblin's place, and does not start there again. {machine} no longer works for this board.</p>
        <button type="button" className="labelled-button" disabled={pending} onClick={() => void confirm()}>Leave {machine}</button>
        <button type="button" className="labelled-button" disabled={pending} onClick={() => setIsAsking(false)}>Keep {machine}</button>
      </div>}
      <ClickFeedback text={feedback} />
      {live?.terminal && <RunTerminal run={live} instance={instance} connected={connected} />}
    </div>}
  </>;
}

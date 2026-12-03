import { useEffect, useState, type FormEvent } from "react";
import { message, request } from "./api";
import { object, string, type Run } from "./types";
import { ClickFeedback, useClickFeedback } from "./click-feedback";
import { runMark } from "./feedback";
import { isLive } from "./remote-fix";
import { RunTerminal } from "./run-terminal";

// #3314: on the board on this PC, a machine of his own on his tailnet is
// added by the address he signs in to it with over SSH, with no visit there.
// Add runs goblins link add in a terminal of its own, drawn here while it
// runs, as a Remote access fix's is, and the machine then shows in the list
// above it. A refusal or an add that fails says why beside it for a moment,
// as a Remote access fix does, and a failed add offers to take the machine's
// new host key, which only a key he changed himself warrants.
export function MachineAdd({ instance, runs, connected }: { instance: string; runs: Run[]; connected: boolean }) {
  const [address, setAddress] = useState("");
  const [isNewHostKey, setIsNewHostKey] = useState(false);
  const [pending, setPending] = useState(false);
  const [feedback, showFeedback] = useClickFeedback();
  // The add this field started, and the one whose end it took in: a success
  // clears the field once, and a failure offers the new host key while it is
  // the newest.
  const [started, setStarted] = useState("");
  const [ended, setEnded] = useState("");
  const add = runs.find((run) => run.id === started);
  const endedAdd = add && add.state !== "ready" && add.state !== "running" ? add : undefined;
  if (endedAdd && ended !== endedAdd.id) {
    setEnded(endedAdd.id);
    if (endedAdd.state === "succeeded") { setAddress(""); setIsNewHostKey(false); }
  }
  const mark = endedAdd ? runMark(endedAdd) : undefined;
  const failure = mark?.trouble ? mark.label : "";
  useEffect(() => { if (failure) showFeedback(failure); }, [failure, showFeedback]);
  if (location.hostname !== "127.0.0.1" && location.hostname !== "[::1]") return null;
  const live = isLive(add) ? add : undefined;
  const isBusy = pending || !!live;
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setPending(true);
    showFeedback("");
    setStarted("");
    try {
      const answer = await request("/api/link/add", undefined, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": instance }, body: JSON.stringify({ address: address.trim(), new_host_key: isNewHostKey }) });
      setStarted(string(object(answer).run_id));
    } catch (error: unknown) { showFeedback(message(error)); }
    finally { setPending(false); }
  };
  return <section className="machine-add" aria-label="Add a machine">
    <form onSubmit={(event) => void submit(event)}>
      <input type="text" value={address} placeholder="you@machine" aria-label="SSH address of the machine to add" autoComplete="off" autoCapitalize="off" spellCheck={false}
        disabled={isBusy} onChange={(event) => setAddress(event.target.value)} />
      <button type="submit" className="labelled-button" aria-busy={isBusy} disabled={!connected || !instance || !address.trim() || isBusy}>
        {isBusy && <span className="card-start-spinner" aria-hidden="true" />}Add machine
      </button>
    </form>
    <ClickFeedback text={feedback} />
    {failure && <label className="machine-add-host-key">
      <input type="checkbox" checked={isNewHostKey} disabled={isBusy} onChange={(event) => setIsNewHostKey(event.target.checked)} />
      I changed its host key myself, so take its new one
    </label>}
    {live?.terminal && <RunTerminal run={live} instance={instance} connected={connected} />}
  </section>;
}

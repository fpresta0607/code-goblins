import { useState } from "react";
import { message, request } from "./api";
import { Icon } from "./Icon";
import { onThisMachine } from "./credentials";
import { ClickFeedback, useClickFeedback } from "./click-feedback";
import { QuitDialog } from "./quit-dialog";
import type { Snapshot } from "./types";
import "./harness-update.css";

// Quit, on the line under the CEO panel's header row (#3050), on the board
// on this PC alone and only on one that owns a fleet. His press asks once,
// and the supervisor proves the board his and does the rest. While it quits
// it takes no press, once it quit it says what ended and how much memory
// came back, and a press the supervisor refused says why for a moment.
export function QuitButton({ snapshot }: { snapshot: Snapshot }) {
  const [isAsking, setAsking] = useState(false);
  const [isPending, setPending] = useState(false);
  const [feedback, showFeedback] = useClickFeedback();
  const quit = snapshot.quit;
  if (!onThisMachine(window.location.hostname) || !snapshot.quittable && !quit) return null;
  if (quit?.state === "ended") return <p className="quit-report" role="status">{quit.report}</p>;
  if (quit?.state === "quitting") return <button className="harness-update quit-fleet" disabled aria-busy="true"><span className="card-start-spinner" aria-hidden="true" />Quitting…</button>;
  const press = async () => {
    setPending(true);
    showFeedback("");
    try {
      await request("/api/quit", undefined, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": snapshot.instance }, body: "{}" });
    } catch (error: unknown) {
      showFeedback(message(error));
    } finally {
      setPending(false);
      setAsking(false);
    }
  };
  return <>
    <button className="harness-update quit-fleet" aria-label="Quit Code Goblins" onClick={() => { showFeedback(""); setAsking(true); }}><Icon name="stop-circle" />Quit</button>
    <ClickFeedback text={feedback} />
    {isAsking && <QuitDialog isPending={isPending} onQuit={() => void press()} onClose={() => setAsking(false)} />}
  </>;
}

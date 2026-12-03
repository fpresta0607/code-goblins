import { useState } from "react";
import type { Snapshot } from "./types";
import { message, request } from "./api";
import { Icon } from "./Icon";
import { ClickFeedback, useClickFeedback } from "./click-feedback";

// Reopen is offered only for a CEO that is not running and that no start
// already brings back, such as the comeback's after a restart (#3207).
export const isCeoReopenOffered = (snapshot: Snapshot) => !snapshot.ceo_runs && !snapshot.ceo_opening;

// Reopen the CEO brings a closed CEO back as goblins does, from the CEO's bar
// and from the item that says the supervisor stopped bringing back a CEO that
// kept ending. The board shows the reopened CEO from its next snapshot, so a
// reopen that worked has nothing more to say here. While another start brings
// the CEO back the button is not drawn, but stays mounted, so a press of it
// keeps saying it is under way and a refusal still shows.
export function ReopenCeoButton({ snapshot }: { snapshot: Snapshot }) {
  const [isReopening, setReopening] = useState(false);
  const [feedback, showFeedback] = useClickFeedback();
  const reopen = async () => {
    setReopening(true);
    showFeedback("");
    try {
      await request("/api/ceo/reopen", undefined, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": snapshot.instance }, body: "{}" });
    } catch (error: unknown) { showFeedback(message(error)); } finally {
      setReopening(false);
    }
  };
  return <>
    {(isReopening || isCeoReopenOffered(snapshot)) && <button className="labelled-button primary" disabled={isReopening} onClick={() => void reopen()}><Icon name="play" />{isReopening ? "Reopening the CEO…" : "Reopen the CEO"}</button>}
    <ClickFeedback text={feedback} />
  </>;
}

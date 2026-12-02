import { useEffect, useId, useRef } from "react";
import { Avatar } from "./Avatar";

// The one question before Quit, since a quit ends every goblin's terminal and
// the CEO's: what the quit does, in the order it does it. Cancel has the
// focus, so Enter alone quits nothing, and Quit says it is working while the
// supervisor answers.
export function QuitDialog({ isPending, onQuit, onClose }: { isPending: boolean; onQuit: () => void; onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const title = useId(), description = useId();
  useEffect(() => {
    const element = dialog.current;
    const source = document.activeElement;
    element?.showModal();
    element?.querySelector<HTMLButtonElement>(".stop-task-choices button:last-child")?.focus();
    return () => { element?.close(); if (source instanceof HTMLElement && source.isConnected) source.focus(); };
  }, []);
  return <dialog ref={dialog} className="stop-task-dialog restart-pc-dialog" aria-labelledby={title} aria-describedby={description} onKeyDown={(event) => { if (event.key === "Escape") event.stopPropagation(); }} onCancel={(event) => { event.preventDefault(); onClose(); }}>
    <Avatar persona="ceo" />
    <h2 id={title}>Quit Code Goblins?</h2>
    <p id={description}>A quit ends every process Code Goblins started, and nothing else.</p>
    <ol className="restart-pc-steps">
      <li>The CEO is told first.</li>
      <li>Every working goblin writes its handoff and pauses until Code Goblins opens again.</li>
      <li>Every process Code Goblins started ends: the goblins' terminals and the CEO's, the gate daemon and its agents, test and build runs, and WSL work only goblins started.</li>
      <li>It says what ended and how much memory came back. When you open Code Goblins again, the CEO and the goblins come back by themselves.</li>
    </ol>
    <div className="stop-task-choices">
      <button className="primary" disabled={isPending} aria-busy={isPending} onClick={onQuit}>{isPending ? <><span className="card-start-spinner" aria-hidden="true" />Quitting…</> : "Quit"}</button>
      <button onClick={onClose}>Cancel</button>
    </div>
  </dialog>;
}

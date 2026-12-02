import { useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Icon } from "./Icon";
import type { ScheduledAsk } from "./types";
import "./actions-spend.css";
import "./scheduled-asks.css";

function localTime(time: string) {
  return <time dateTime={time}>{new Date(time).toLocaleString("en-US", { weekday: "short", month: "short", day: "numeric", hour: "numeric", minute: "2-digit" })}</time>;
}

// The asks goblins schedule keeps for the CEO, on the CEO's row once there is
// one: how many run, and a window that lists each rule, when it runs, its
// project and ask, its next run and its last (#3038). The rules are changed
// with goblins schedule, so the window only shows them.
export function ScheduledAsks({ asks }: { asks?: ScheduledAsk[] }) {
  const [isOpen, setIsOpen] = useState(false);
  if (!asks?.length) return null;
  const running = asks.filter((ask) => !ask.paused).length;
  const label = `Scheduled asks: ${running} of ${asks.length} running`;
  return <>
    <button className="actions-spend-header scheduled-asks-header" aria-label={label} data-tip={label} aria-haspopup="dialog" aria-expanded={isOpen} onClick={() => setIsOpen(true)}>
      <Icon name="clock" /><span>{running}/{asks.length}</span>
    </button>
    {isOpen && createPortal(<ScheduledAsksPanel asks={asks} onClose={() => setIsOpen(false)} />, document.body)}
  </>;
}

function ScheduledAsksPanel({ asks, onClose }: { asks: ScheduledAsk[]; onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const close = useRef<HTMLButtonElement>(null);
  const title = useId();
  useEffect(() => {
    const element = dialog.current;
    const source = document.activeElement;
    element?.showModal();
    close.current?.focus();
    return () => { element?.close(); if (source instanceof HTMLElement && source.isConnected) source.focus(); };
  }, []);
  return <dialog ref={dialog} className="actions-spend-panel scheduled-asks-panel" aria-labelledby={title} onKeyDown={(event) => { if (event.key === "Escape") event.stopPropagation(); }} onCancel={(event) => { event.preventDefault(); onClose(); }}>
    <header className="actions-spend-title">
      <h2 id={title}>Scheduled asks</h2>
      <button ref={close} className="icon-button" aria-label="Close scheduled asks" onClick={onClose}><Icon name="close" /></button>
    </header>
    <ul className="scheduled-asks-list">
      {asks.map((ask) => <li key={ask.name}>
        <p className="scheduled-asks-name"><strong>{ask.name}</strong><span className={ask.paused ? "scheduled-asks-paused" : "scheduled-asks-running"}>{ask.paused ? "Paused" : "Running"}</span></p>
        <p className="muted">{ask.schedule} · {ask.project}</p>
        <p className="scheduled-asks-ask">{ask.ask}</p>
        <dl>
          <div><dt>Next</dt><dd>{ask.next ? localTime(ask.next) : "None while paused"}</dd></div>
          <div><dt>Last</dt><dd>{ask.last ? <>{ask.last.result}, {localTime(ask.last.at)}{ask.last.count > 1 && <> ({ask.last.count} runs at once)</>}</> : "Not run yet"}</dd></div>
        </dl>
      </li>)}
    </ul>
    <p className="muted scheduled-asks-note">A scheduled ask carries no authority to merge or deliver. Change these with goblins schedule.</p>
  </dialog>;
}

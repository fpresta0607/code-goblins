import { useLayoutEffect, useRef } from "react";
import { AppBadgeSetting } from "./app-badge-setting";
import { CeoSettings } from "./ceo-settings";
import { ChatStyleSetting } from "./chat-style-setting";
import { Icon } from "./Icon";
import { RemoteAccessSetting } from "./remote-access-setting";
import type { Snapshot } from "./types";
import { WorkerMachines } from "./worker-machines";
import "./settings-panel.css";

// Settings (#3041): the board's settings in one side panel that the top bar's
// cog opens, each one press further. Each control works as it did where it
// came from, and Connectors opens its page as the top bar's tab did. The
// panel arrives the first time it opens, never with Home. It is a modal
// dialog, so X, Escape or a press beside it closes it, and the keyboard goes
// back to the cog.
export function SettingsPanel({ snapshot, connected, canTour, onClose, onTour, onConnectors }: {
  snapshot: Snapshot; connected: boolean; canTour: boolean; onClose: () => void; onTour: () => void; onConnectors: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const element = dialog.current;
    const source = document.activeElement;
    element?.showModal();
    return () => { element?.close(); if (source instanceof HTMLElement && source.isConnected) source.focus(); };
  }, []);
  return <dialog ref={dialog} className="settings-panel" aria-labelledby="settings-title"
    onKeyDown={(event) => { if (event.key === "Escape") event.stopPropagation(); }}
    onCancel={(event) => { event.preventDefault(); onClose(); }}
    onClick={(event) => { if (event.target === event.currentTarget) onClose(); }}>
    <div className="settings-body">
      <header className="settings-head">
        <h2 id="settings-title">Settings</h2>
        <button className="icon-button" aria-label="Close settings" onClick={onClose}><Icon name="close" /></button>
      </header>
      <section aria-labelledby="settings-general">
        <h3 id="settings-general">General</h3>
        {canTour && <button className="labelled-button" onClick={onTour}><Icon name="question" />Replay the tour</button>}
        <ChatStyleSetting />
        {!snapshot.example && <AppBadgeSetting instance={snapshot.instance} />}
      </section>
      <section aria-labelledby="settings-connectors">
        <h3 id="settings-connectors">Connectors</h3>
        <p className="muted">What the fleet can reach, where each connector lives, and what needs a look.</p>
        <button className="labelled-button" onClick={onConnectors}><Icon name="plug" />Open Connectors<Icon name="next" /></button>
      </section>
      <section aria-labelledby="settings-ceo">
        <h3 id="settings-ceo">CEO</h3>
        <CeoSettings snapshot={snapshot} />
      </section>
      {!snapshot.example && <section aria-labelledby="settings-devices">
        <h3 id="settings-devices">Devices</h3>
        <RemoteAccessSetting instance={snapshot.instance} runs={snapshot.runs || []} connected={connected} />
        <WorkerMachines />
      </section>}
    </div>
  </dialog>;
}

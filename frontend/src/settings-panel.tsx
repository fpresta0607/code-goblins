import { useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { AppBadgeSetting } from "./app-badge-setting";
import { CeoSettings } from "./ceo-settings";
import { ChatStyleSetting } from "./chat-style-setting";
import type { Place } from "./connector-place";
import { ConnectorsPage } from "./connectors-page";
import { Icon } from "./Icon";
import { MachineAdd } from "./machine-add";
import { RemoteAccessSetting } from "./remote-access-setting";
import type { Snapshot } from "./types";
import { WorkerMachines } from "./worker-machines";
import "./settings-panel.css";

export type SettingsTab = "General" | "Connectors" | "CEO" | "Devices";

// Settings (#3041): the board's settings in one side panel that the top bar's
// cog opens, in tabs, each setting one press further. Each control works as
// it did where it came from, and the Connectors tab is the Connectors page
// itself, for which the panel widens so its places stay at its left (the
// Overlord, 2026-12-02: "connectors will just be apart of the settings" and
// "clean settings tbss"). The panel arrives the first time it opens, never
// with the board. A tab is drawn the first time it is shown and kept while
// Settings is open, so a choice not yet saved, as the CEO's harness, outlasts
// a look at another tab. It is a modal dialog, so X, Escape or a press beside
// it closes it, and the keyboard goes back to what opened it. A question a tab
// asks, as Connectors' Add, is a dialog over it whose Escape React hands up to
// Settings too, so Settings closes only on its own.
export function SettingsPanel({ snapshot, connected, canTour, tab, connectorsStart, onTab, onClose, onTour, onWhatsNew, onRepair }: {
  snapshot: Snapshot; connected: boolean; canTour: boolean; tab: SettingsTab;
  // connectorsStart is the place the Connectors tab opens at.
  connectorsStart: Place; onTab: (tab: SettingsTab) => void;
  onClose: () => void; onTour: () => void; onWhatsNew: () => void; onRepair: (key: string) => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const element = dialog.current;
    const source = document.activeElement;
    element?.showModal();
    return () => { element?.close(); if (source instanceof HTMLElement && source.isConnected) source.focus(); };
  }, []);
  const [drawn, setDrawn] = useState<SettingsTab[]>([tab]);
  if (!drawn.includes(tab)) setDrawn([...drawn, tab]);
  const tabs: SettingsTab[] = snapshot.example ? ["General", "Connectors", "CEO"] : ["General", "Connectors", "CEO", "Devices"];
  const move = (event: KeyboardEvent<HTMLDivElement>) => {
    const step = event.key === "ArrowRight" ? 1 : event.key === "ArrowLeft" ? -1 : 0;
    if (!step) return;
    event.preventDefault();
    const next = tabs[(tabs.indexOf(tab) + step + tabs.length) % tabs.length];
    onTab(next);
    document.getElementById("settings-tab-" + next)?.focus();
  };
  return <dialog ref={dialog} className={"settings-panel" + (tab === "Connectors" ? " is-wide" : "")} aria-labelledby="settings-title"
    onKeyDown={(event) => { if (event.key === "Escape") event.stopPropagation(); }}
    onCancel={(event) => { if (event.target !== event.currentTarget) return; event.preventDefault(); onClose(); }}
    onClick={(event) => { if (event.target === event.currentTarget) onClose(); }}>
    <div className="settings-body">
      <header className="settings-head">
        <h2 id="settings-title">Settings</h2>
        <button className="icon-button" aria-label="Close settings" onClick={onClose}><Icon name="close" /></button>
      </header>
      <div className="settings-tabs" role="tablist" aria-label="Settings" onKeyDown={move}>
        {tabs.map((each) => <button key={each} type="button" role="tab" id={"settings-tab-" + each} aria-selected={each === tab} aria-controls={"settings-tab-panel-" + each} tabIndex={each === tab ? 0 : -1} onClick={() => onTab(each)}>{each}</button>)}
      </div>
      {drawn.map((each) => <div key={each} className="settings-tab-panel" role="tabpanel" id={"settings-tab-panel-" + each} aria-labelledby={"settings-tab-" + each} hidden={each !== tab}>
        {each === "General" ? <>
          {canTour && <button className="labelled-button" onClick={onTour}><Icon name="question" />Replay the tour</button>}
          <button className="labelled-button" onClick={onWhatsNew}><Icon name="sparkle" />What's new</button>
          <ChatStyleSetting />
          {!snapshot.example && <AppBadgeSetting instance={snapshot.instance} />}
        </> : each === "Connectors" ? <ConnectorsPage snapshot={snapshot} start={connectorsStart} onRepair={onRepair} />
        : each === "CEO" ? <CeoSettings snapshot={snapshot} />
        : <>
          <RemoteAccessSetting instance={snapshot.instance} runs={snapshot.runs || []} connected={connected} />
          <WorkerMachines instance={snapshot.instance} runs={snapshot.runs || []} connected={connected} />
          <MachineAdd instance={snapshot.instance} runs={snapshot.runs || []} connected={connected} />
        </>}
      </div>)}
    </div>
  </dialog>;
}

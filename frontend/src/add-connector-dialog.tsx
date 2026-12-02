import { useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { addTargets, addWords, type DiscoverEntry } from "./connector-discover";
import { Icon } from "./Icon";

// Asks before Add changes anything (#3021): which project it goes in, among
// those that lack it, and what Add will do there. Cancel, the default,
// changes nothing. While Add runs both choices wait; a refusal is said here,
// in full, and the dialog stays for him to read it. Focus returns to what
// opened it, or to the element fallbackFocus names once an addition took that
// away.
export function AddConnectorDialog({ entry, projects, error, isAdding, fallbackFocus, onAdd, onCancel }: {
  entry: DiscoverEntry; projects: string[]; error: string; isAdding: boolean; fallbackFocus: string; onAdd: (project: string) => void; onCancel: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const title = useId(), description = useId(), picker = useId();
  const targets = addTargets(entry, projects);
  const [project, setProject] = useState(targets[0] ?? "");
  useEffect(() => {
    const element = dialog.current;
    const source = document.activeElement;
    element?.showModal();
    element?.querySelector<HTMLButtonElement>(".remove-connector-cancel")?.focus();
    return () => {
      element?.close();
      if (source instanceof HTMLElement && source.isConnected) source.focus();
      else document.getElementById(fallbackFocus)?.focus();
    };
  }, [fallbackFocus]);
  return createPortal(<dialog ref={dialog} className="forget-login remove-connector" aria-labelledby={title} aria-describedby={description}
    onKeyDown={(event) => { if (event.key === "Escape") event.stopPropagation(); }} onCancel={(event) => { event.preventDefault(); if (!isAdding) onCancel(); }}>
    <h2 id={title}>Add {entry.name}?</h2>
    {targets.length > 1 && <label className="add-connector-project" htmlFor={picker}>Project
      <select id={picker} value={project} disabled={isAdding} onChange={(event) => setProject(event.currentTarget.value)}>
        {targets.map((each) => <option key={each} value={each}>{each}</option>)}
      </select>
    </label>}
    <p id={description}>{addWords(entry, project)}</p>
    {error && <p className="remove-connector-error" role="alert">Nothing changed: {error}</p>}
    <div className="forget-login-choices">
      <button type="button" className="remove-connector-cancel" disabled={isAdding} onClick={onCancel}>{error ? "Close" : "Cancel"}</button>
      {!error && <button type="button" className="add-connector-confirm" disabled={isAdding} onClick={() => onAdd(project)}><Icon name="plus" />{isAdding ? "Adding..." : "Add"}</button>}
    </div>
  </dialog>, document.body);
}

import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { Icon } from "./Icon";

// A terminal the picker lists: its key in the switch order and its name.
export interface TerminalEntry { key: string; name: string }

// On a touch screen the panel's name opens a list of every terminal, the
// CEO's first, and a pick shows that one (the Overlord, 2026-12-03: "if I
// click ceo in header it should open a dropdown menu of all goblin terminals
// to select and display", #3353). The list opens on the terminal shown and
// closes on a pick or on Escape, which hand the keyboard back to the name,
// and on a press anywhere else; Up and Down move through it. It hangs from
// the header, as the chat style's menu does.
export function TerminalPicker({ title, entries, current, onPick }: { title: string; entries: TerminalEntry[]; current: string; onPick: (key: string) => void }) {
  const [isOpen, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!isOpen) return;
    box.current?.querySelector<HTMLElement>("[aria-checked=true]")?.focus();
    const away = (event: PointerEvent) => { if (event.target instanceof Node && !box.current?.contains(event.target)) setOpen(false); };
    document.addEventListener("pointerdown", away);
    return () => document.removeEventListener("pointerdown", away);
  }, [isOpen]);
  useLayoutEffect(() => {
    const menu = box.current;
    return () => { if (menu?.contains(document.activeElement)) menu.closest<HTMLElement>(".context-pane")?.focus({ preventScroll: true }); };
  }, []);
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (!isOpen) return;
    if (event.key === "Escape") {
      // The panel's own Escape, which closes it or goes back, is not for this press.
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
      button.current?.focus();
    } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      const items = [...box.current!.querySelectorAll<HTMLElement>("[role=menuitemradio]")];
      const at = items.indexOf(document.activeElement as HTMLElement);
      items[(at + (event.key === "ArrowDown" ? 1 : items.length - 1)) % items.length]?.focus();
    }
  };
  const pick = (key: string) => {
    setOpen(false);
    button.current?.focus();
    if (key !== current) onPick(key);
  };
  return <div ref={box} className="terminal-picker" onKeyDown={onKeyDown}>
    <h2 id="panel-title"><button ref={button} className="terminal-picker-button" aria-haspopup="menu" aria-expanded={isOpen} onClick={() => setOpen(!isOpen)}><span>{title}</span><Icon name="chevron" /></button></h2>
    {isOpen && <div className="panel-more-menu terminal-picker-menu" role="menu" aria-label="Terminals">
      {entries.map((entry) => <button key={entry.key} className="labelled-button" role="menuitemradio" aria-checked={entry.key === current} onClick={() => pick(entry.key)}><span>{entry.name}</span></button>)}
    </div>}
  </div>;
}

import { TOUCH_KEYS, type TouchKey } from "./terminal-keys";

// On a touch screen a terminal has a row of the keys a phone's keyboard
// lacks, Escape first, under its screen, so a harness's prompt or menu that
// waits for Escape can be left from a phone (#3323). It takes a strip of its
// own, never a corner of the screen, so it covers no line of the terminal, and
// a press keeps the keyboard where it is.
export function TerminalKeyRow({ onKey }: { onKey: (key: TouchKey) => void }) {
  return <div className="terminal-key-row" role="group" aria-label="Terminal keys">
    {TOUCH_KEYS.map(({ name, label }) => <button key={name} type="button" aria-label={name} onPointerDown={(event) => event.preventDefault()} onClick={() => onKey(name)}>{label}</button>)}
  </div>;
}

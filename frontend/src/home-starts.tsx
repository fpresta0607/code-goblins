import "./home.css";

// START_MESSAGE carries a quick start's words to the box, which puts them in
// for him to finish or send (composer.tsx).
export const START_MESSAGE = "ceo-start-message";
const STARTS = ["What waits on me?", "Start a goblin on an issue", "What landed today?"];

// Home's quick starts (#3203), under the box of an empty Home chat, or under
// its greeting on a phone. A start never sends: it fills the box, so nothing
// reaches the CEO until he presses Send, and it shows only while the box is
// empty (home.css), so it never replaces what he wrote.
export function HomeStarts() {
  return <div className="home-starts" role="group" aria-label="Quick starts">
    {STARTS.map((text) => <button key={text} type="button" onClick={() => window.dispatchEvent(new CustomEvent<string>(START_MESSAGE, { detail: text }))}>{text}</button>)}
  </div>;
}

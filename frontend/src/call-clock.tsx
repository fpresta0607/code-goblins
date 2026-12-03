import { elapsed } from "./claude-transcript";
import { useNow } from "./clock";

// How long a call still running has run, since its harness recorded it, as
// Claude Code counts its own turn: a command of a minute and more that read a
// bare Running looked stalled (#3188). It reads its clock every second only
// while it shows.
export function CallClock({ since }: { since: string }) {
  const now = useNow(1000);
  const text = elapsed(since, now);
  return text ? <span className="call-clock">{text}</span> : null;
}

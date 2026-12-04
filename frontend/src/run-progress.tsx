import type { RunLine } from "./run-status";
import "./run-progress.css";

// The line at the end of a goblin's session while its verify, gate run or CI
// runs: what runs and how far it got, as one line that changes in place as
// the run moves, never a new row each minute (#3368). It shows while the
// session works too, since the run is the goblin's work its chat does not
// otherwise show (the Overlord, 2026-12-03: "It shows in his session, nothing's
// happening").
export function RunProgress({ run }: { run: RunLine }) {
  return <div className="run-progress plain-status phase-pr-pending" role="status" aria-label="Run in progress">
    <span className="status-dot" />
    <span className="run-progress-head">{run.head}</span>
    {run.progress && <span className="run-progress-detail">{run.progress}</span>}
  </div>;
}

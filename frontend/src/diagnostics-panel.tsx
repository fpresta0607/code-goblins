import type { Snapshot, Task } from "./types";
import { DiskMeter } from "./DiskMeter";
import { needsLook } from "./diagnostics";
import { MemoryMeter } from "./MemoryMeter";
import { guardAction } from "./start";
import { goblinName } from "./task-words";

// Home's Diagnostics panel (#3121), whose code arrives the first time it
// opens: the machine meters the Board shows at the head of Tasks, drawn here
// alone on Home so they never show twice; Needs a look, each goblin's helper,
// job or gate run that failed or went silent, a press opening that goblin on
// Home; and what the memory guard last did. With nothing to look at it says
// so in one line.
export function DiagnosticsPanel({ snapshot, now, onOpen }: { snapshot: Snapshot; now: number; onOpen: (task: Task, source: HTMLElement) => void }) {
  const { memory, disk } = snapshot;
  const looks = needsLook(snapshot, now);
  const guard = memory ? guardAction(memory) : "";
  return <div className="diagnostics">
    {memory ? <div className="task-meters"><MemoryMeter memory={memory} disk={disk ?? null} processors={snapshot.processors ?? null} gpu={snapshot.gpu ?? null} /></div>
      : disk ? <div className="task-meters"><div className="memory"><DiskMeter disk={disk} /></div></div>
      : <p className="diagnostics-line">No reading of the machine has arrived.</p>}
    {looks.length > 0 && <>
      <h3 className="column-divider">Needs a look<span className="column-count">{looks.length}</span></h3>
      <ul className="diagnostics-looks" aria-label="Needs a look">
        {looks.map((look) => <li key={look.task.id + " " + look.node.id}>
          <button onClick={(event) => onOpen(look.task, event.currentTarget)}>
            <strong>{look.task.goblin_name || goblinName(look.task)}</strong> <span>{look.what}</span> <span className="diagnostics-when">{look.when}</span>
          </button>
        </li>)}
      </ul>
    </>}
    {guard && <p className="diagnostics-line">{guard}</p>}
    {!looks.length && !guard && <p className="diagnostics-line">Nothing needs a look.</p>}
  </div>;
}

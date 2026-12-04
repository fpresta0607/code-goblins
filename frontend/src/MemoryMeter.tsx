import type { Disk, Gpu, Memory, Processors, ResourceWatch } from "./types";
import { DiskMeter } from "./DiskMeter";
import { GpuMeter } from "./GpuMeter";
import { PoolMeter } from "./pool-meter";
import { ProcessorMeter } from "./ProcessorMeter";
import { ResourceMeter } from "./resource-meter";
import { commitLine, fillScale, freeGigabytes, holdersLine, memoryLabel, memoryMarks, meterScale, meterState, tighter } from "./start";
import { useEasedText } from "./use-eased-text";

// Free memory at the head of Tasks: its name and value, and a bar marked with
// the floor under which nothing starts and the mark at which the next task
// starts (see meterScale), whose tip says what each mark means; the fill's
// colour says which side of them memory is on, and the same in words is for a
// screen reader. While commit (memory plus page file) is the tighter of the
// two, the meter shows commit instead, and its bar's tip says what commit is
// and names the apps holding the most of it. Its label keeps one size either
// way, and its number and bar move from one reading to the next, as every
// meter's in the box does (#3393). The kernel's pools are the second meter in
// the same box, beside memory, when the snapshot names their line (the Overlord,
// 2026-10-18: "the header shows the restart button in terminal cfo for safe
// pc restart"). Free disk, when the snapshot has it, comes next, then how free
// the processors are and how free the GPU is, as the Overlord asked on
// 2026-10-09 ("a meter bar for CPU and GPU as well ...
// matching styling and layout of memory free and disk space in same
// container"). No text sits under a bar or between two meters, whatever the
// scheduler did, as the Overlord ruled on 2026-10-07 ("dont need extra text
// under") and again on 2026-10-09 ("dont display nothing starts text too much
// text"): why nothing starts reaches the CEO as a wake. Each measure of the
// supervisor's watch of the machine that is past its line is a row of its own
// after GPU while it stays past it (ResourceMeter).
export function MemoryMeter({ memory, disk = null, processors = null, gpu = null, resources = null }: { memory: Memory; disk?: Disk | null; processors?: Processors | null; gpu?: Gpu | null; resources?: ResourceWatch | null }) {
  const state = meterState(memory), scale = meterScale(memory), label = memoryLabel(memory);
  const free = useEasedText<HTMLElement>(tighter(memory).free, (shown) => `${freeGigabytes(shown)} GB`, label.shown);
  const tip = [memoryMarks(memory), commitLine(memory), holdersLine(memory)].filter(Boolean).join(" ");
  return <div className="memory" role="group" aria-label="Memory">
    <div className="memory-line"><span className="steady-label" data-room={label.other}>{label.shown}</span><strong ref={free} /></div>
    <div className="memory-bar" key={label.shown} data-tip={tip}>
      {scale && <>
        <span className={"memory-fill " + state.tone} style={{ transform: fillScale(scale.fill) }} />
        <span className="memory-mark floor" style={{ left: `${scale.floor}%` }} />
        <span className="memory-mark" style={{ left: `${scale.next}%` }} />
      </>}
    </div>
    <p className="sr-only">{state.text} {tip}</p>
    {memory.pool_line > 0 && <PoolMeter memory={memory} />}
    {disk && <DiskMeter disk={disk} />}
    {processors && <ProcessorMeter processors={processors} />}
    {gpu && <GpuMeter gpu={gpu} />}
    {resources && <ResourceMeter watch={resources} />}
  </div>;
}

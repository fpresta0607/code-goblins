import type { Gpu } from "./types";
import { fillScale, gpuFill, gpuFreeMemory, gpuMarks, gpuShown } from "./start";
import { useEasedText } from "./use-eased-text";

// How much of its own memory the graphics adapter with the most of it has
// free (see gpuShown), the last meter in the memory meter's box, on a bar with
// no mark, since no start waits on the GPU; its tip names each adapter's own
// memory free and the app holding most of it, and the same in words is for a
// screen reader. It shares the memory meter's look, with nothing written
// under its bar, and is left out when no adapter has memory of its own.
export function GpuMeter({ gpu }: { gpu: Gpu }) {
  const shown = gpuShown(gpu);
  const free = useEasedText<HTMLElement>(shown ? shown.memory_used : 0, (used) => shown ? gpuFreeMemory({ ...shown, memory_used: used }) : "", shown?.name);
  if (!shown) return null;
  const tip = gpuMarks(gpu);
  return <div className="disk-meter" role="group" aria-label="GPU">
    <div className="memory-line"><span>GPU memory free</span><strong ref={free} /></div>
    <div className="memory-bar" key={shown.name} data-tip={tip} data-tip-align="start">
      <span className="memory-fill ready" style={{ transform: fillScale(gpuFill(shown)) }} />
    </div>
    <p className="sr-only">{tip}</p>
  </div>;
}

import type { Memory } from "./types";
import { fillScale, kernelPools, poolMarks, poolScale, poolState } from "./start";
import { useEasedText } from "./use-eased-text";

// The kernel's paged and nonpaged pools together, the meter under memory in
// the memory meter's box, on a bar marked at the line past which free memory
// can no longer hold the fleet (see poolScale), whose tip gives each pool and
// the tags that grew most since the sign-in began; the fill turns red past the
// line, where the CEO's panel offers Restart PC, and the same in words is for
// a screen reader. It shares the memory meter's look, with nothing written
// under its bar.
export function PoolMeter({ memory }: { memory: Memory }) {
  const state = poolState(memory), scale = poolScale(memory), tip = poolMarks(memory);
  const held = useEasedText<HTMLElement>(kernelPools(memory), (shown) => `${(shown / 2 ** 30).toFixed(1)} GB`);
  return <div className="disk-meter" role="group" aria-label="Held by Windows">
    <div className="memory-line"><span>Held by Windows</span><strong ref={held} /></div>
    <div className="memory-bar" data-tip={tip}>
      {scale && <>
        <span className={"memory-fill " + state.tone} style={{ transform: fillScale(scale.fill) }} />
        <span className="memory-mark floor" style={{ left: `${scale.line}%` }} />
      </>}
    </div>
    <p className="sr-only">{state.text} {tip}</p>
  </div>;
}

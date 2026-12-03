import type { ResourceWatch } from "./types";
import { pastTheirLine, resourceScale, resourceTip, resourceValue } from "./resource-watch";

// Each measure of the supervisor's watch of the machine that is past its
// line, a meter row of its own in the memory meter's box under GPU, from the
// sample that crosses until the one that clears (#3214): its name and value,
// a red bar marked at its line, whose tip says since when, the worst, and what
// it holds up. It shares the memory meter's look, with nothing written under
// its bar; the CEO is woken for each crossing and its clearing.
export function ResourceMeter({ watch }: { watch: ResourceWatch }) {
  return <>{pastTheirLine(watch).map((measure) => {
    const scale = resourceScale(measure), tip = resourceTip(measure);
    return <div key={measure.key} className="disk-meter" role="group" aria-label={measure.name}>
      <div className="memory-line"><span>{measure.name}</span><strong>{measure.unread ? "unread" : resourceValue(measure.value, measure.unit)}</strong></div>
      <div className="memory-bar" data-tip={tip} data-tip-align="start">
        <span className="memory-fill under" style={{ width: `${scale.fill}%` }} />
        <span className="memory-mark" style={{ left: `${scale.line}%` }} />
      </div>
      <p className="sr-only">{measure.name} is past its line. {tip}</p>
    </div>;
  })}</>;
}

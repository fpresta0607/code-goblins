import type { ResourceMeasure } from "./types";
import { resourceScale, resourceTip, resourceValue } from "./resource-watch";
import { fillWidth } from "./start";
import { useEased } from "./use-eased";

// One measure of the watch past its line, as a meter row (ResourceMeter): its
// name and value, a red bar marked at its line, whose tip says since when, the
// worst, and what it holds up. Its value and bar move from one reading to the
// next, as every meter's in the box do (#3393).
export function ResourceRow({ measure }: { measure: ResourceMeasure }) {
  const value = useEased(measure.value);
  const scale = resourceScale(measure), tip = resourceTip(measure);
  return <div className="disk-meter" role="group" aria-label={measure.name}>
    <div className="memory-line"><span>{measure.name}</span><strong>{measure.unread ? "unread" : resourceValue(value, measure.unit)}</strong></div>
    <div className="memory-bar" data-tip={tip} data-tip-align="start">
      <span className="memory-fill under" style={{ width: fillWidth(scale.fill) }} />
      <span className="memory-mark" style={{ left: `${scale.line}%` }} />
    </div>
    <p className="sr-only">{measure.name} is past its line. {tip}</p>
  </div>;
}

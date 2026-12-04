import type { ResourceWatch } from "./types";
import { pastTheirLine } from "./resource-watch";
import { ResourceRow } from "./resource-row";

// Each measure of the supervisor's watch of the machine that is past its
// line, a meter row of its own in the memory meter's box under GPU, from the
// sample that crosses until the one that clears (#3214). It shares the memory
// meter's look, with nothing written under its bar (ResourceRow); the CEO is
// woken for each crossing and its clearing.
export function ResourceMeter({ watch }: { watch: ResourceWatch }) {
  return <>{pastTheirLine(watch).map((measure) => <ResourceRow key={measure.key} measure={measure} />)}</>;
}

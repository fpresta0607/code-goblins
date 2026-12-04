import type { ResourceMeasure, ResourceWatch } from "./types.ts";

// A measure's value in the unit a person reads it in, as the supervisor's
// wakes and goblins doctor say it (ResourceValue).
export function resourceValue(value: number, unit: string): string {
  switch (unit) {
    case "ms":
      if (value < 10) return `${value.toFixed(1)} ms`;
      if (value < 1000) return `${value.toFixed(0)} ms`;
      if (value < 60_000) return `${(value / 1000).toFixed(1)} s`;
      return minutesAndSeconds(Math.round(value / 1000));
    case "%": return `${value.toFixed(0)}%`;
    case "GB": return `${value.toFixed(1)} GB`;
    case "min": return `${value.toFixed(0)} min`;
  }
  return `${value} ${unit}`;
}

function minutesAndSeconds(seconds: number): string {
  const hours = Math.floor(seconds / 3600), minutes = Math.floor(seconds % 3600 / 60), rest = seconds % 60;
  return (hours > 0 ? `${hours}h${minutes}m` : `${minutes}m`) + `${rest}s`;
}

// The measures of the watch that are past their line, each of which the
// board shows as a meter until it clears.
export function pastTheirLine(watch: ResourceWatch | null): ResourceMeasure[] {
  return watch ? watch.measures.filter((measure) => measure.is_over) : [];
}

// A crossed measure's bar spans twice its line, so the line's mark sits at
// its middle: the fill and the mark as percents of the bar.
export function resourceScale(measure: ResourceMeasure): { fill: number; line: number } {
  const span = 2 * measure.line || 1;
  return { fill: Math.min(100, Math.max(0, measure.value / span * 100)), line: 50 };
}

// What a crossed measure's bar shows, for its tip: since when it is past its
// line and the worst it read, what it holds up, and what the mark means.
export function resourceTip(measure: ResourceMeasure): string {
  const line = resourceValue(measure.line, measure.unit);
  const since = new Date(measure.since).toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
  const parts = [`Past its ${line} line since ${since}, at worst ${resourceValue(measure.worst, measure.unit)}.`];
  if (measure.unread) parts.push(`Its last sample was not read: ${measure.unread}.`);
  if (measure.holds) parts.push(`It holds up ${measure.holds}.`);
  parts.push(`White mark: the ${line} line.`);
  return parts.join(" ");
}

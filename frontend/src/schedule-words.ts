// A time typed in his words, the way the Dots app and ChatGPT's scheduled
// tasks set one from a prompt (#3427): a day, a time or both, such as
// "tomorrow 9am", "Friday at 8", "Dec 6 2pm" or "in 2 hours", read in the
// browser's own time zone as the next such moment ahead. A day alone runs at
// 9 AM, and tonight at 8 PM. An hour from 1 to 6 with no AM or PM is in the
// afternoon, since nobody schedules work for 3 at night, an hour tonight is in
// the evening, and every reading is shown back to him before it saves. A time
// today that has passed is refused, never moved to next year.
export type TimeReading = { at: Date } | { problem: string };

const WEEKDAYS = ["sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"];
const MONTHS = ["january", "february", "march", "april", "may", "june", "july", "august", "september", "october", "november", "december"];
const UNITS: Record<string, number> = { minute: 60_000, hour: 3_600_000, day: 86_400_000, week: 604_800_000 };
const PASSED = "That time has passed. Choose a time ahead.";

type Day = { kind: "date"; year?: number; month: number; day: number } | { kind: "weekday"; weekday: number; isNext: boolean } | { kind: "today" | "tonight" | "tomorrow" };
interface Clock { hour: number; minute: number }

export function readTime(words: string, now: Date): TimeReading {
  const text = words.trim().toLowerCase().replace(/,/g, " ").replace(/\s+/g, " ");
  const unclear = { problem: `I could not read "${words.trim()}" as a time. Try "tomorrow 9am", "Friday at 8" or "Dec 6 2pm".` };
  const relative = /^in (\d+) (minute|min|hour|hr|day|week)s?$/.exec(text.replace(/\bmins?\b/, "minute").replace(/\bhrs?\b/, "hour"));
  if (relative) {
    const at = new Date(now.getTime() + Number(relative[1]) * UNITS[relative[2]]);
    return Number.isNaN(at.getTime()) ? unclear : at > now ? { at } : { problem: PASSED };
  }
  const whole = dayOf(text);
  if (whole) return resolve(whole, undefined, now);
  const time = clockOf(text);
  if (time) return resolve(undefined, time, now);
  for (let split = text.lastIndexOf(" "); split > 0; split = text.lastIndexOf(" ", split - 1)) {
    const day = dayOf(text.slice(0, split));
    const clock = clockOf(text.slice(split + 1));
    if (day && clock) return resolve(day, clock, now);
  }
  return unclear;
}

// resolve finds the moment a day and a time name, either of which may be
// missing, as the next one ahead of now.
function resolve(day: Day | undefined, clock: Clock | undefined, now: Date): TimeReading {
  const { hour, minute } = clock ? { minute: clock.minute, hour: day?.kind === "tonight" && clock.hour < 12 ? clock.hour + 12 : clock.hour } : { hour: day?.kind === "tonight" ? 20 : 9, minute: 0 };
  const on = (date: Date, add = 0) => new Date(date.getFullYear(), date.getMonth(), date.getDate() + add, hour, minute);
  let at: Date;
  if (!day) {
    at = on(now);
    if (at <= now) at = on(now, 1);
  } else if (day.kind === "date") {
    at = new Date(day.year ?? now.getFullYear(), day.month, day.day, hour, minute);
    const isToday = day.month === now.getMonth() && day.day === now.getDate();
    if (day.year === undefined && at <= now && !isToday) at = new Date(now.getFullYear() + 1, day.month, day.day, hour, minute);
  } else if (day.kind === "weekday") {
    let add = day.isNext ? 1 : 0;
    while ((now.getDay() + add) % 7 !== day.weekday || on(now, add) <= now) add++;
    at = on(now, add);
  } else {
    at = on(now, day.kind === "tomorrow" ? 1 : 0);
  }
  return at > now ? { at } : { problem: PASSED };
}

// dayOf reads a day: today, tonight, tomorrow, a weekday with or without next
// or this, or a written date such as Dec 6, 6 December, 12/24 or 2026-12-24.
function dayOf(text: string): Day | null {
  if (text === "today" || text === "tonight" || text === "tomorrow") return { kind: text };
  const weekday = /^(next |this )?([a-z]+)$/.exec(text);
  const named = weekday && WEEKDAYS.findIndex((name) => weekday[2].length >= 3 && name.startsWith(weekday[2]));
  if (weekday && named !== null && named >= 0) return { kind: "weekday", weekday: named, isNext: weekday[1] === "next " };
  const iso = /^(\d{4})-(\d{1,2})-(\d{1,2})$/.exec(text);
  if (iso) return date(Number(iso[2]) - 1, Number(iso[3]), Number(iso[1]));
  const slashed = /^(\d{1,2})\/(\d{1,2})(?:\/(\d{4}))?$/.exec(text);
  if (slashed) return date(Number(slashed[1]) - 1, Number(slashed[2]), slashed[3] ? Number(slashed[3]) : undefined);
  const monthFirst = /^([a-z]+)\.? (\d{1,2})(?:st|nd|rd|th)?(?: (\d{4}))?$/.exec(text);
  const dayFirst = /^(\d{1,2})(?:st|nd|rd|th)? ([a-z]+)\.?(?: (\d{4}))?$/.exec(text);
  const [month, day, year] = monthFirst ? [monthFirst[1], monthFirst[2], monthFirst[3]] : dayFirst ? [dayFirst[2], dayFirst[1], dayFirst[3]] : [];
  const index = month && month.length >= 3 ? MONTHS.findIndex((name) => name.startsWith(month)) : -1;
  return index >= 0 ? date(index, Number(day), year ? Number(year) : undefined) : null;
}

// date is a calendar day that exists, never Feb 30.
function date(month: number, day: number, year?: number): Day | null {
  const check = new Date(year ?? 2028, month, day);
  return check.getMonth() === month && check.getDate() === day ? { kind: "date", year, month, day } : null;
}

// clockOf reads a time of day, with or without at: noon, midnight, 9am,
// 9:30 pm, 14:00 or a bare hour.
function clockOf(text: string): Clock | null {
  const match = /^(?:at )?(?:(noon|midnight)|(\d{1,2})(?::(\d{2}))? ?(am|pm|a\.m\.|p\.m\.)?)$/.exec(text);
  if (!match) return null;
  if (match[1]) return { hour: match[1] === "noon" ? 12 : 0, minute: 0 };
  let hour = Number(match[2]);
  const minute = Number(match[3] ?? 0);
  const meridiem = match[4]?.[0];
  if (minute > 59 || hour > (meridiem ? 12 : 23) || meridiem && hour === 0) return null;
  if (meridiem) hour = hour % 12 + (meridiem === "p" ? 12 : 0);
  else if (hour >= 1 && hour <= 6) hour += 12;
  return { hour, minute };
}

// runsAt is a moment in the browser's time zone with the zone named, such as
// Fri, Dec 4, 11:00 PM CST.
export function runsAt(at: Date): string {
  return at.toLocaleString(undefined, { weekday: "short", month: "short", day: "numeric", hour: "numeric", minute: "2-digit", timeZoneName: "short" });
}

// timeUntil says how long until then in its two largest units, such as in
// 1 day 14 hours, or now once it is less than a minute away.
export function timeUntil(then: Date, now: Date): string {
  const minutes = Math.floor((then.getTime() - now.getTime()) / 60_000);
  if (minutes < 1) return "now";
  const parts: [number, string][] = [[Math.floor(minutes / 1440), "day"], [Math.floor(minutes / 60) % 24, "hour"], [minutes % 60, "minute"]];
  const first = parts.findIndex(([count]) => count > 0);
  return "in " + parts.slice(first, first + 2).filter(([count]) => count > 0).map(([count, unit]) => `${count} ${unit}${count === 1 ? "" : "s"}`).join(" ");
}

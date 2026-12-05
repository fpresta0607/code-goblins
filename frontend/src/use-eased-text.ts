import { useLayoutEffect, useRef, type RefObject } from "react";

// EASE_MS is how long a meter takes to move from one reading to the next, the
// same as its bar's move in styles.css.
const EASE_MS = 600;

// useEasedText writes show(value) into the element its ref is given, and when
// value changes, the readings between the one last shown and it over EASE_MS,
// easing out as the bar does, so a meter's number moves to a new reading
// rather than jumping (#3393). It writes the text itself, frame by frame and
// outside React, so a reading costs its meter one render (#1716), and only a
// text that changed, so a change too small to show redraws nothing. A reading
// whose text is the one shown, as the few megabytes memory moves between two
// beats a second apart on a meter of tenths of a gigabyte, runs no frame at
// all (#3395). A value of
// another quantity, such as commit in place of memory, shows at once, since no
// reading lies between the two, as does a new one with reduced motion.
export function useEasedText<Target extends HTMLElement>(value: number, show: (value: number) => string, quantity = ""): RefObject<Target | null> {
  const element = useRef<Target>(null);
  const last = useRef<{ value: number; quantity: string } | null>(null);
  const isReduced = matchMedia("(prefers-reduced-motion: reduce)").matches;
  useLayoutEffect(() => {
    const node = element.current;
    if (!node) return;
    const write = (shown: number) => {
      last.current = { value: shown, quantity };
      const text = show(shown);
      if (node.textContent !== text) node.textContent = text;
    };
    const from = !isReduced && last.current?.quantity === quantity ? last.current.value : value;
    if (from === value || show(from) === show(value)) {
      write(value);
      return;
    }
    const began = performance.now();
    let frame = requestAnimationFrame(function step(now) {
      // A frame's time is when it began, which on a busy machine comes before
      // the reading did, and easing a time before the start overshoots back.
      const progress = Math.min(1, Math.max(0, (now - began) / EASE_MS));
      write(progress === 1 ? value : from + (value - from) * (1 - (1 - progress) ** 3));
      if (progress < 1) frame = requestAnimationFrame(step);
    });
    return () => cancelAnimationFrame(frame);
  }, [value, show, quantity, isReduced]);
  return element;
}

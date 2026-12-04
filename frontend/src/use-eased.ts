import { useEffect, useRef, useState } from "react";

// EASE_MS is how long a meter takes to move from one reading to the next, the
// same as its bar's move in styles.css.
const EASE_MS = 600;

// useEased gives value, and when it changes, the readings between the one
// last shown and it over EASE_MS, easing out as the bar does, so a meter's
// number moves to a new reading rather than jumping (#3393). A value that did
// not change starts nothing. A value of another quantity, such as commit in
// place of memory, shows at once, since no reading lies between the two, as
// does a new one with reduced motion.
export function useEased(value: number, quantity = ""): number {
  const [shown, setShown] = useState({ value, quantity });
  const last = useRef(shown);
  const isReduced = matchMedia("(prefers-reduced-motion: reduce)").matches;
  useEffect(() => {
    if (last.current.value === value && last.current.quantity === quantity) return;
    const from = last.current.quantity === quantity ? last.current.value : value;
    const began = performance.now();
    let frame = requestAnimationFrame(function step(now) {
      // A frame's time is when it began, which on a busy machine comes before
      // the reading did, and easing a time before the start overshoots back.
      const progress = isReduced || from === value ? 1 : Math.min(1, Math.max(0, (now - began) / EASE_MS));
      last.current = { value: progress === 1 ? value : from + (value - from) * (1 - (1 - progress) ** 3), quantity };
      setShown(last.current);
      if (progress < 1) frame = requestAnimationFrame(step);
    });
    return () => cancelAnimationFrame(frame);
  }, [value, quantity, isReduced]);
  return isReduced || shown.quantity !== quantity ? value : shown.value;
}

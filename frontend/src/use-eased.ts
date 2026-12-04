import { useEffect, useRef, useState } from "react";

// EASE_MS is how long a meter takes to move from one reading to the next, the
// same as its bar's move in styles.css.
const EASE_MS = 600;

// useEased gives value, and when it changes, the readings between the one
// last shown and it over EASE_MS, easing out as the bar does, so a meter's
// number moves to a new reading rather than jumping (#3393). A value that did
// not change starts nothing, and with reduced motion a new one shows at once.
export function useEased(value: number): number {
  const [shown, setShown] = useState(value);
  const last = useRef(value);
  const isReduced = matchMedia("(prefers-reduced-motion: reduce)").matches;
  useEffect(() => {
    const from = last.current;
    if (from === value) return;
    const began = performance.now();
    let frame = requestAnimationFrame(function step(now) {
      // A frame's time is when it began, which on a busy machine comes before
      // the reading did, and easing a time before the start overshoots back.
      const progress = isReduced ? 1 : Math.min(1, Math.max(0, (now - began) / EASE_MS));
      last.current = progress === 1 ? value : from + (value - from) * (1 - (1 - progress) ** 3);
      setShown(last.current);
      if (progress < 1) frame = requestAnimationFrame(step);
    });
    return () => cancelAnimationFrame(frame);
  }, [value, isReduced]);
  return isReduced ? value : shown;
}

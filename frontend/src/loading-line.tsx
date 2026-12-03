// The board's one loading look: a spinner and a line of words, as the line
// that says the messages are connecting reads (the Overlord, 2026-12-02:
// "amtch connecting messages keeping loads uniform across teh app", #3219).
// One that stands in for a whole view or panel is centered in its space; one
// shown beside what is already there keeps its place, and className places it.
export function LoadingLine({ text, isCentered = false, className = "" }: { text: string; isCentered?: boolean; className?: string }) {
  return <p className={"loading-line" + (isCentered ? " centered" : "") + (className ? " " + className : "")} role="status"><span className="loading-spinner" aria-hidden="true" />{text}</p>;
}

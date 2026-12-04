import { CopyValue } from "./CopyValue";
import { Disclosure } from "./Disclosure";
import "./merge-train.css";

// A CEO job's Details, wherever the job shows, named for a screen reader by
// what the job does: the command the CEO ran and, while it runs, the command
// that ends it, each with its copy button, and once it ended how, its exit and
// last words, folded away so the card says only what the job does (#3383).
export function CeoJobDetails({ name, command, stop, outcome }: { name: string; command: string; stop: string; outcome: string }) {
  return <Disclosure kind="disclosure-line ceo-job-details" title={<>Details<span className="sr-only">: {name}</span></>}>
    <span className="ceo-job-command"><span className="ceo-job-label">Command</span><span translate="no"><CopyValue value={command} isPlain label="Copy the command" /></span></span>
    {stop && <span className="ceo-job-command"><span className="ceo-job-label">To end it</span><span translate="no"><CopyValue value={stop} isPlain label="Copy the stop command" /></span></span>}
    {outcome && <span className="ceo-job-command"><span className="ceo-job-label">How it ended</span><span translate="no">{outcome}</span></span>}
  </Disclosure>;
}

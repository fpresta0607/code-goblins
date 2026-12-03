import { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { CommandCenterMenu } from "../../src/command-center-menu";
import type { CommandFocus } from "../../src/CommandCenter";
import { parseSnapshot } from "../../src/types";
import "../../src/styles.css";

// #3113, the Overlord on 2026-12-02: a card he finished on its Scrawl page,
// and a PowerShell command a goblin asked him to run, closed with a green line
// that held his whole answer or the command's whole output. A goblin's
// review, the CEO's question and the goblin's command each wait on him, and
// window.finish(name) is the supervisor's next snapshot: the review or the
// question answered on its page with a long answer, the command ended cleanly
// with a long reason, a second command he answered in words instead of
// running it, or a review he answered from its box whose answer's action has
// aged out of the snapshot.
const LONG_ANSWER = "Ship the calmer layout, but keep the header as it is today, move the filters into the left rail on desktop and under a Filters button on a phone, drop the second row of chips entirely, use the softer green only for the primary action, and before you open the pull request send me pictures at 1440 and 390 pixels of the empty state, the loading state and a list of forty items so I can check the spacing.";
const LONG_REASON = Array.from({ length: 12 }, (_, line) => "Copied C:\\work\\site\\dist\\assets\\chunk-" + line + ".js to the release folder").join("; ");

const at = "2026-12-02T09:00:00Z";
const page = "http://127.0.0.1:4387/session/a1b2";
const task = { id: "cg-site-layout", title: "Calmer site layout", phase: "waiting", generation: "1", verified: false };
const review = { id: "cg-site-layout-mockups", identity: "a".repeat(64), task: task.id, title: "Look at the calmer layout mockups", lavish: page, lavish_page: "C:\\data\\cg-site-layout\\review\\index.html", state: "open", created_at: at, updated_at: at };
const question = { id: "cg-site-layout-filters", identity: "b".repeat(64), task: "", status: "pending", created_at: at, text: "Where should the filters go?", options: ["Left rail", "Top bar"], recommended: "Left rail" };
const run = { id: "copy-release-assets", identity: "c".repeat(64), by: "goblin", task: task.id, title: "Copy the release assets", shell: "powershell", command: "Copy-Item dist\\assets\\* release\\", cwd: "C:\\work\\site", state: "running", created_at: at, expires_at: "2026-12-03T09:00:00Z", ran_at: at, terminal: true };
const command = { id: "restart-preview-server", identity: "d".repeat(64), by: "goblin", task: task.id, title: "Restart the preview server", shell: "powershell", command: "Restart-Service preview", cwd: "C:\\work\\site", state: "ready", created_at: at, expires_at: "2026-12-03T09:00:00Z" };
const draft = { id: "cg-site-layout-empty-state", identity: "e".repeat(64), task: task.id, title: "Which empty state reads better?", state: "open", created_at: at, updated_at: at };
const base = { healthy: true, instance: "fixture", ceo_runs: true, revision: 1, tasks: [task], reviews: [review, draft], questions: [question], runs: [run, command] };
const finished = {
  review: { ...base, revision: 2, reviews: [{ ...review, state: "answered", answered_by: "overlord", answered_in: "page", reason: "You answered on its page; the goblin has it.", answer: LONG_ANSWER, updated_at: "2026-12-02T09:05:00Z" }, draft] },
  question: { ...base, revision: 2, questions: [{ ...question, status: "succeeded", message: "You answered on its page.", answer: LONG_ANSWER, answer_kind: "other", answered_by: "overlord", answered_in: "page", answered_at: "2026-12-02T09:05:00Z" }] },
  run: { ...base, revision: 2, runs: [{ ...run, state: "succeeded", exit_code: 0, output: LONG_REASON.split("; ").join("\n"), reason: LONG_REASON, finished_at: "2026-12-02T09:05:00Z" }, command] },
  command: { ...base, revision: 2, runs: [run, { ...command, state: "withdrawn", reason: "The Overlord answered instead: " + LONG_ANSWER, finished_at: "2026-12-02T09:05:00Z" }] },
  draft: { ...base, revision: 2, reviews: [review, { ...draft, state: "answered", answer: LONG_ANSWER, answer_id: "aged-out-answer", delivered: false, updated_at: "2026-12-02T09:05:00Z" }] },
};
const keys = { review: "review:" + review.id, question: "question:" + question.id, run: "run:" + run.id, command: "run:" + command.id, draft: "review:" + draft.id };
type Name = keyof typeof finished;

declare global { interface Window { finish: (name: Name) => void } }

function DoneLine() {
  const [snapshot, setSnapshot] = useState(() => parseSnapshot(base));
  const [focus, setFocus] = useState<CommandFocus | null>(null);
  useEffect(() => { window.finish = (name) => setSnapshot(parseSnapshot(finished[name])); }, []);
  return <main>
    {(Object.keys(keys) as Name[]).map((name) => <button key={name} onClick={() => setFocus({ key: keys[name], at: Date.now() })}>{"Open the " + name}</button>)}
    <CommandCenterMenu snapshot={snapshot} connected presentations={[]} now={Date.parse("2026-12-02T09:06:00Z")} focus={focus} onUnsent={() => {}} />
  </main>;
}

createRoot(document.getElementById("root")!).render(<DoneLine />);

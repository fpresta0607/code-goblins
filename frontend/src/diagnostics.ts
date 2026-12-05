import type { Snapshot, Task, TreeNode } from "./types.ts";
import { BABY_NAMES, babyFor, forHowLong } from "./fleet-tree.ts";

// A goblin's helper, job or gate run that failed or went silent, as
// Orchestration's fleet tree marks it, which Home's Diagnostics lists under
// Needs a look (#3121): what it was and how long ago.
export interface Look { task: Task; node: TreeNode; what: string; when: string }

// Sub-agents, background shells and monitors come and go inside a goblin's
// own turn, so Needs a look leaves them to its conversation.
const OWN_TURN = new Set(["subagent", "shell", "monitor"]);

export function needsLook(snapshot: Snapshot, now: number): Look[] {
  return snapshot.tasks.flatMap((task) => (task.tree?.children ?? [])
    .filter((node) => (node.state === "failed" || node.state === "silent") && !OWN_TURN.has(babyFor(node)))
    .map((node) => {
      const span = forHowLong(node, now);
      const when = node.state === "failed" ? "failed " + span : span === "just started" ? "silent just now" : "silent for " + span;
      return { task, node, what: BABY_NAMES[babyFor(node)], when };
    }));
}

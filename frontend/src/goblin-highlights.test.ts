import { test } from "node:test";
import assert from "node:assert/strict";
import { highlightGroups, parseHighlights } from "./goblin-highlights.ts";
import { parseSnapshot } from "./types.ts";

const at = "2026-12-03T23:30:00Z";
const goblin = (id: string, name: string, fields: Record<string, unknown> = {}) => ({
  id, title: name + "'s task; Claude Code", goblin_name: name, goblin_title: "Show Runner", project: "code-goblins", phase: "working", verified: false,
  generation: id + "-1", harness: "claude", backend: "native", since: at, ...fields,
});
const board = parseSnapshot({ healthy: true, instance: "board-token", revision: 1, at, attention: [], tasks: [goblin("cg-wanda", "Wanda"), goblin("cg-ivy", "Ivy")] });
// The groups as the supervisor serves them (internal/supervisor/highlights.go).
const served = (task: string, generation: string, ...pictures: [string, string, string][]) => ({
  task, generation, conversation: "c-" + task, pictures: pictures.map(([id, tool, name]) => ({ id, tool, name, at })),
});

test("a goblin's group names it, its board title and its phase, and says what its newest picture is", () => {
  // Arrange
  const listed = parseHighlights({ goblins: [served("cg-wanda", "cg-wanda-1", ["p2", "Read", "after-phone.png"], ["p1", "view_image", "before-phone.png"])] });

  // Act
  const [group] = highlightGroups(listed, board);

  // Assert
  assert.equal(group.name, "Wanda - Show Runner");
  assert.equal(group.title, "Wanda's task");
  assert.equal(group.status.text, "Working");
  assert.equal(group.line, "Read after-phone.png");
  assert.deepEqual(group.pictures.map((each) => each.verb), ["Read", "Viewed"]);
  assert.deepEqual([...new URL(group.pictures[0].src, "http://board").searchParams], [
    ["task", "cg-wanda"], ["generation", "cg-wanda-1"], ["token", "board-token"], ["picture", "p2"], ["conversation", "c-cg-wanda"],
  ]);
});

test("each goblin keeps one group, in the order the supervisor lists them", () => {
  // Arrange
  const listed = parseHighlights({ goblins: [served("cg-ivy", "cg-ivy-1", ["i1", "Read", "a.png"]), served("cg-wanda", "cg-wanda-1", ["w2", "Read", "b.png"], ["w1", "Read", "c.png"])] });

  // Act
  const groups = highlightGroups(listed, board);

  // Assert
  assert.deepEqual(groups.map((group) => [group.task.id, group.pictures.length]), [["cg-ivy", 1], ["cg-wanda", 2]]);
});

for (const [name, group] of [
  ["a goblin that restarted since", served("cg-wanda", "cg-wanda-0", ["p", "Read", "a.png"])],
  ["a task the board no longer shows", served("cg-gone", "cg-gone-1", ["p", "Read", "a.png"])],
  ["a group with no picture", served("cg-ivy", "cg-ivy-1")],
] as const) {
  test("no group is drawn for " + name, () => {
    // Act
    const groups = highlightGroups(parseHighlights({ goblins: [group] }), board);

    // Assert
    assert.deepEqual(groups, []);
  });
}

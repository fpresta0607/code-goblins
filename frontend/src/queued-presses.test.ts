import { test } from "node:test";
import assert from "node:assert/strict";
import { answerQueued, isShown, pressQueued, queuedPresses, refuseQueued, SEND_NOW_SETTLE_MS, settleQueuedPresses } from "./queued-presses.ts";
import { parseAction, type Action } from "./types.ts";

// Each test names its own messages, as the presses live for the page's life.
const message = (id: string, fields: Record<string, unknown> = {}): Action => parseAction({ id, kind: "message", task_id: "goblin-one", status: "queued", text: "use staging", updated_at: "2026-12-01T09:00:00Z", ...fields })!;

test("a second press on a message waits while the supervisor has not answered the first, so nothing is asked twice", () => {
  // Arrange
  const queued = message("twice");

  // Act
  const first = pressQueued(queued, "withdraw");
  const again = pressQueued(queued, "withdraw");
  const sendNow = pressQueued(queued, "now");

  // Assert
  assert.equal(first, true);
  assert.equal(again, false);
  assert.equal(sendNow, false);
  assert.equal(queuedPresses().get("twice")?.kind, "withdraw");
});

test("a Cancel the supervisor refused puts the message back as it was, to press again", () => {
  // Arrange
  const queued = message("refused");
  pressQueued(queued, "withdraw");

  // Act
  refuseQueued("refused");

  // Assert
  assert.equal(queuedPresses().has("refused"), false);
  assert.equal(pressQueued(queued, "withdraw"), true);
});

test("a Cancel the supervisor refused after it took a Send now puts the message back reading Sending, as it was", () => {
  // Arrange
  const queued = message("sent-then-refused");
  pressQueued(queued, "now");
  answerQueued(queued.id);
  pressQueued(queued, "withdraw");

  // Act
  refuseQueued(queued.id);

  // Assert
  const press = queuedPresses().get(queued.id);
  assert.deepEqual(press, { kind: "now", updatedAt: queued.updated_at, isAnswered: true, isSettling: false });
  assert.equal(isShown(press, queued), true);
});

test("a Send now whose while ran out as a Cancel of it waited gives way, once that Cancel is refused, as it would have without it", (context) => {
  // Arrange
  context.mock.timers.enable({ apis: ["setTimeout"] });
  const queued = message("settled-under-cancel", { status: "running", awaiting: { task: "goblin-one", since: "2026-12-01T09:00:00Z", is_held: true } });
  pressQueued(queued, "now");
  answerQueued(queued.id);
  pressQueued(queued, "withdraw");
  context.mock.timers.tick(SEND_NOW_SETTLE_MS);
  const moved = message(queued.id, { status: "running", awaiting: { task: "goblin-one", since: "2026-12-01T09:00:00Z", is_held: true }, updated_at: "2026-12-01T09:00:01Z" });

  // Act
  refuseQueued(queued.id);

  // Assert
  const press = queuedPresses().get(queued.id);
  assert.equal(press?.kind, "now");
  assert.equal(isShown(press, queued), true);
  assert.equal(isShown(press, moved), false);
});

test("a Cancel the supervisor took keeps the message off the board, whatever snapshot comes after", () => {
  // Arrange
  const queued = message("cancelled");
  pressQueued(queued, "withdraw");
  answerQueued("cancelled");

  // Act
  settleQueuedPresses([queued]);
  settleQueuedPresses([]);

  // Assert
  assert.deepEqual(queuedPresses().get("cancelled"), { kind: "withdraw", updatedAt: queued.updated_at, isAnswered: true, isSettling: false });
  assert.equal(pressQueued(queued, "now"), false);
});

for (const { name, status } of [{ name: "sent", status: "succeeded" }, { name: "gone", status: "" }]) {
  test(`a Send now the supervisor took gives way once the board's snapshot shows the message ${name}`, () => {
    // Arrange
    const queued = message("now-" + name);
    pressQueued(queued, "now");
    answerQueued(queued.id);

    // Act
    settleQueuedPresses([queued]);
    const whileWaiting = queuedPresses().has(queued.id);
    settleQueuedPresses(status ? [message(queued.id, { status })] : []);

    // Assert
    assert.equal(whileWaiting, true);
    assert.equal(queuedPresses().has(queued.id), false);
  });
}

test("a Send now the supervisor has not answered holds through any snapshot", () => {
  // Arrange
  const queued = message("unanswered");
  pressQueued(queued, "now");

  // Act
  settleQueuedPresses([]);

  // Assert
  assert.equal(queuedPresses().get("unanswered")?.isAnswered, false);
});

test("a Send now whose message still waits after its harness had its while reads Queued once the board's copy moved on, never before", (context) => {
  // Arrange
  context.mock.timers.enable({ apis: ["setTimeout"] });
  const queued = message("still-held", { status: "running", awaiting: { task: "goblin-one", since: "2026-12-01T09:00:00Z", is_held: true } });
  pressQueued(queued, "now");
  answerQueued(queued.id);
  const moved = message(queued.id, { status: "running", awaiting: { task: "goblin-one", since: "2026-12-01T09:00:00Z", is_held: true }, updated_at: "2026-12-01T09:00:01Z" });

  // Act
  const early = isShown(queuedPresses().get(queued.id), moved);
  context.mock.timers.tick(SEND_NOW_SETTLE_MS);
  const press = queuedPresses().get(queued.id);

  // Assert
  assert.equal(early, true);
  assert.equal(isShown(press, queued), true);
  assert.equal(isShown(press, moved), false);
  assert.equal(pressQueued(moved, "now"), true);
});

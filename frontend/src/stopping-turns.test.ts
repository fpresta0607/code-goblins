import { test } from "node:test";
import assert from "node:assert/strict";
import { isStoppingTurn, STOP_WAIT_MS, stoppedTurn, stopTurn } from "./stopping-turns.ts";

// escapes is an Escape key that counts its presses and says whether each
// reached its terminal.
const escapes = (isLive = true) => {
  const pressed = { count: 0 };
  return { pressed, escape: () => { pressed.count += 1; return isLive; } };
};

test("Stop presses Escape once however often he presses it while the turn stops", () => {
  // Arrange
  const { pressed, escape } = escapes();

  // Act
  const first = stopTurn("once", escape);
  const again = stopTurn("once", escape);

  // Assert
  assert.equal(first, true);
  assert.equal(again, false);
  assert.equal(pressed.count, 1);
  assert.equal(isStoppingTurn("once"), true);
});

test("Stop that reached no terminal reads as no stop", () => {
  // Arrange
  const { escape } = escapes(false);

  // Act
  const pressed = stopTurn("closed", escape);

  // Assert
  assert.equal(pressed, false);
  assert.equal(isStoppingTurn("closed"), false);
});

test("the turn's end gives Stop back at once", () => {
  // Arrange
  const { pressed, escape } = escapes();
  stopTurn("ended", escape);

  // Act
  stoppedTurn("ended");

  // Assert
  assert.equal(isStoppingTurn("ended"), false);
  assert.equal(stopTurn("ended", escape), true);
  assert.equal(pressed.count, 2);
});

test("a turn its harness does not stop gives Stop back after its while, and an earlier press's while ends no later one", (context) => {
  // Arrange
  context.mock.timers.enable({ apis: ["setTimeout"] });
  const { pressed, escape } = escapes();
  stopTurn("stuck", escape);
  context.mock.timers.tick(STOP_WAIT_MS / 2);
  stoppedTurn("stuck");
  stopTurn("stuck", escape);

  // Act
  context.mock.timers.tick(STOP_WAIT_MS / 2);
  const afterFirstWhile = isStoppingTurn("stuck");
  context.mock.timers.tick(STOP_WAIT_MS / 2);

  // Assert
  assert.equal(afterFirstWhile, true);
  assert.equal(isStoppingTurn("stuck"), false);
  assert.equal(pressed.count, 2);
});

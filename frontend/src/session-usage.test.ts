import { test } from "node:test";
import assert from "node:assert/strict";
import { parseSnapshot, type KeySpend, type SubscriptionUsage } from "./types.ts";
import { formatAge, formatCount, formatUSD, usageReadings } from "./session-usage.ts";
import { subscriptionState } from "./subscription-usage.ts";

const usage = {
  input_tokens: 1_400_000, output_tokens: 289_000, cache_read_tokens: 208_000_000,
  cost_usd: 3.209, context_tokens: 593_000, context_window: 1_000_000,
};
// The board holds an allowance fresh for an hour from when it was read.
const NOW = Date.parse("2026-10-28T09:00:00Z");
const week = (provider: "claude" | "codex", percentRemaining: number | null, status: SubscriptionUsage["status"] = "available"): SubscriptionUsage =>
  ({ provider, status, percent_remaining: percentRemaining, read_at: "2026-10-28T08:59:00Z", resets_at: "", source: "oauth", floor_percent: 5 });
const key = (spent: number | null, limit: number | null, status: KeySpend["status"] = "available"): KeySpend =>
  ({ provider: "openrouter", status, spent_usd: spent, limit_usd: limit, remaining_usd: null, period: "monthly", resets_at: "", read_at: "", byok_usd: null, includes_byok: false, blocking: null, profile: "default", detail: "" });

test("a session's context reads as its share of the model's window, with the tokens behind it", () => {
  // Act
  const readings = usageReadings("claude", NOW, usage);

  // Assert
  assert.deepEqual(readings, [{ key: "context", label: "Context", percent: 59.3, detail: "593k of 1.0M tokens" }]);
});

for (const [name, contextTokens, contextWindow] of [["no window", 24_000, 0], ["no tokens yet", 0, 1_000_000]] as const) {
  test(`a context with ${name} draws no reading rather than an empty one`, () => {
    // Act
    const readings = usageReadings("claude", NOW, { ...usage, context_tokens: contextTokens, context_window: contextWindow });

    // Assert
    assert.deepEqual(readings, []);
  });
}

test("a context past its window reads full, never past it", () => {
  assert.equal(usageReadings("pi", NOW, { ...usage, context_tokens: 1_200_000 })[0].percent, 100);
});

for (const harness of ["claude", "codex"] as const) {
  test(`a ${harness} session reads the week its own subscription has left`, () => {
    // Arrange
    const subscriptions = [week("claude", 12), week("codex", 70)];

    // Act
    const readings = usageReadings(harness, NOW, undefined, subscriptions);

    // Assert
    const left = harness === "claude" ? 12 : 70;
    assert.deepEqual(readings, [{ key: "week", label: "Week", percent: left, detail: "Reset time unknown", left: { text: left + "% left", isNearReserve: false } }]);
  });
}

// The board's dial reads the week as what is left (the Overlord, 2026-10-29:
// "you could put it like 48% left to match the usage meter dial on the
// left-hand side of the screen"), so the box reads the dial's own number with
// the word "left", draws that share, and warns where the dial does.
for (const left of [0, 50, 95, 100]) {
  test(`a week with ${left}% left reads ${left}% left, as the board's dial does`, () => {
    // Arrange
    const subscription = week("claude", left);
    const dial = subscriptionState(subscription, NOW);

    // Act
    const readings = usageReadings("claude", NOW, undefined, [subscription]);

    // Assert
    assert.equal(dial.text, left + "%");
    assert.deepEqual(readings.map((reading) => ({ percent: reading.percent, ...reading.left })), [{ percent: left, text: left + "% left", isNearReserve: dial.isNearReserve }]);
  });
}

test("a Claude session on an account reads that account's week from the snapshot", () => {
  // Arrange
  const snapshot = parseSnapshot({ healthy: true, tasks: [{ id: "on-two", harness: "claude", account: "two", verified: false }], subscriptions: [week("claude", 12), { ...week("claude", 40), account: "two" }] });

  // Act
  const readings = usageReadings("claude", NOW, undefined, snapshot.subscriptions, [], snapshot.tasks[0].account);

  // Assert
  assert.deepEqual(readings.map((reading) => reading.left?.text), ["40% left"]);
});

// A reading the dial shows as "?" draws no week pie: one not read, one the
// supervisor or the dial holds stale, read over an hour ago or before the week
// it read reset, and one whose sign-in is needed.
for (const [name, subscription] of [["unread", week("claude", null)], ["stale", week("claude", 40, "stale")], ["signed out", week("claude", 40, "auth_required")],
  ["read over an hour ago", { ...week("claude", 40), read_at: "2026-10-28T07:59:00Z" }], ["past its reset", { ...week("claude", 40), resets_at: "2026-10-28T08:30:00Z" }]] as const) {
  test(`a subscription that is ${name} draws no week reading`, () => {
    assert.deepEqual(usageReadings("claude", NOW, usage, [subscription]).map((reading) => reading.key), ["context"]);
  });
}

test("a pi session reads its key's spend against the key's limit", () => {
  // Act
  const readings = usageReadings("pi", NOW, undefined, [week("claude", 12)], [key(4, 20)]);

  // Assert
  assert.deepEqual(readings, [{ key: "spend", label: "Key spend", percent: 20, detail: "$4.000 of $20.000" }]);
});

for (const [name, spend] of [["no limit", key(4, null)], ["unread spend", key(null, 20)], ["an unavailable key", key(4, 20, "unavailable")]] as const) {
  test(`a pi key with ${name} draws no spend reading`, () => {
    assert.deepEqual(usageReadings("pi", NOW, undefined, [], [spend]), []);
  });
}

test("a session that is not working carries the time of the last thing it wrote", () => {
  // Arrange
  const now = Date.parse("2026-10-26T12:00:00Z");

  // Act
  const age = formatAge("2026-10-26T09:00:00Z", now);

  // Assert
  assert.equal(age, "3h ago");
});

test("the numbers are drawn as the harness draws them", () => {
  assert.deepEqual([formatCount(0), formatCount(999), formatCount(1400), formatCount(1_400_000), formatCount(208_000_000)], ["0", "999", "1.4k", "1.4M", "208M"]);
  assert.equal(formatUSD(3.209), "$3.209");
});

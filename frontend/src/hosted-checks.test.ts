import assert from "node:assert/strict";
import test from "node:test";
import { hostedChecksLook } from "./hosted-checks.ts";
import type { HostedChecks } from "./types.ts";

const pr = "https://github.com/o/r/pull/209";
const checks = (overrides: Partial<HostedChecks>): HostedChecks => ({ head: "", state: "pending", checks: 9, done: 0, started: "", ended: "", failed: [], rate_limited: [], link: "", approved: false, ...overrides });

test("each state of a pull request's checks reads in plain words and opens its checks", () => {
  for (const [state, text, tip, tone] of [
    ["pending", "Testing", "9 checks, still running", "pending"],
    ["incomplete", "Checks incomplete", "The complete check list could not be read", "pending"],
    ["passed", "Checks passed", "All 9 checks passed", "passed"],
  ] as const) {
    const look = hostedChecksLook(checks({ state }), pr);
    assert.deepEqual(look, { text, tip, tone, url: pr + "/checks" });
  }
});

test("checks still running read Testing, as a pull request on a merge train does, and open the run that tests it", () => {
  const look = hostedChecksLook(checks({ state: "pending", link: "https://github.com/o/r/actions/runs/5/job/50" }), pr);

  assert.deepEqual(look, { text: "Testing", tip: "9 checks, still running", tone: "pending", url: "https://github.com/o/r/actions/runs/5/job/50" });
});

test("a head whose workflow run has not started reads Waiting for runners and opens that run", () => {
  const look = hostedChecksLook(checks({ state: "waiting", checks: 1, link: "https://github.com/o/r/actions/runs/47052159590" }), pr);

  assert.deepEqual(look, { text: "Waiting for runners", tip: "A workflow run of this head waits for a runner, so nothing has tested it yet", tone: "pending", url: "https://github.com/o/r/actions/runs/47052159590" });
});

test("a failure names the failed checks and opens the first one's own page", () => {
  const look = hostedChecksLook(checks({ state: "failed", failed: ["go (rest)", "frontend"], link: "https://github.com/o/r/actions/runs/5/job/50" }), pr);

  assert.deepEqual(look, { text: "Checks failed", tip: "Failed: go (rest), frontend", tone: "failed", url: "https://github.com/o/r/actions/runs/5/job/50" });
});

test("a cancelled run says so and names what was cancelled", () => {
  const look = hostedChecksLook(checks({ state: "cancelled", failed: ["test"], link: "https://github.com/o/r/actions/runs/5/job/50" }), pr);

  assert.deepEqual(look, { text: "Checks cancelled", tip: "Cancelled: test", tone: "cancelled", url: "https://github.com/o/r/actions/runs/5/job/50" });
});

test("a failed check's page off GitHub opens the pull request's checks instead, and nothing opens without a GitHub pull request", () => {
  const offGitHub = hostedChecksLook(checks({ state: "failed", failed: ["GitGuardian Security Checks"], link: "https://dashboard.gitguardian.com/workspace/1/incidents" }), pr);
  const noPullRequest = hostedChecksLook(checks({ state: "failed", failed: ["test"], link: "javascript:alert(1)" }), "javascript:alert(1)");

  assert.equal(offGitHub.url, pr + "/checks");
  assert.equal(noPullRequest.url, "");
});

test("one check is counted as one", () => {
  assert.equal(hostedChecksLook(checks({ state: "passed", checks: 1 }), pr).tip, "All 1 check passed");
});

test("a deploy the host rate limited is named in the tip, never hidden, whatever the other checks say", () => {
  for (const [state, failed, tip] of [
    ["passed", [], "All 9 checks passed. The host rate limited the deploy of Vercel, which never built this head"],
    ["failed", ["go"], "Failed: go. The host rate limited the deploy of Vercel, which never built this head"],
  ] as const) {
    const look = hostedChecksLook(checks({ state, failed: [...failed], rate_limited: ["Vercel"] }), pr);

    assert.equal(look.tip, tip);
  }
});

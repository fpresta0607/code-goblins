import test from "node:test";
import assert from "node:assert/strict";
import { credentialAsk, credentialFinish, credentialHeading, credentialSettled, fetchOffer, linkLabel, onThisMachine, readersOf, stepText, stillNeeded, storeCommand, storedHow, terminalNames, valueWarnings, whereItGoes } from "./credentials.ts";
import { boardAlerts, outlived } from "./alertRules.ts";
import { ceoSummary } from "./ceoSummary.ts";
import { settledLabel, waitingItems } from "./commandQueue.ts";
import type { CredentialRequest, Run, Snapshot, Task } from "./types.ts";
import { parseSnapshot } from "./types.ts";

const request = (changes: Partial<CredentialRequest> = {}): CredentialRequest => ({
  id: "cred-0123456789abcdef", generation: "g", identity: "i", by: "goblin", task: "add-billing",
  task_generation: "", grant_service: "",
  project: "precisiondocs", names: ["STRIPE_SECRET_KEY", "DATABASE_URL"], plain: [], labels: {}, why: "Charge test cards", link: "", steps: [],
  window: false, window_state: "", received: [], mail: null,
  env_file: "", existing: [], held: [], hints: [], services: {}, state: "open", saved: [], replaced: [], typed: [], fetched: [], written: [], reason: "",
  created_at: "2026-10-01T03:00:00Z", expires_at: "2026-10-02T03:00:00Z", closed_at: "", fetch: null, ...changes,
});

const board = (credentials: CredentialRequest[], runs: Run[] = []): Snapshot =>
  ({ tasks: [{ id: "add-billing", title: "Add Stripe billing", phase: "working", generation: "g1" } as Task], questions: [], reviews: [], runs, credentials, attention: [] as string[], afk: { state: "off" } }) as unknown as Snapshot;

test("a service grant card names the service and task, and records its granted outcome", () => {
  const [card] = parseSnapshot({ healthy: true, credentials: [{ ...request({ names: [] }), grant_service: "stripe", task_generation: "g1" }] }).credentials || [];
  assert.equal(credentialAsk(card), "Grant stripe to add-billing");
  assert.equal(credentialHeading(card), "Grant stripe to add-billing");
  assert.equal(credentialSettled({ ...card, state: "granted" }), "Granted stripe to add-billing");
});

test("a recorded grant whose script refresh failed keeps its recovery instruction in the completed card and History", () => {
  const reason = "spawn: the record of add-billing changed as asked, but its auth.ps1 was not rewritten, so run goblins auth refresh add-billing: task cleanup is in progress";
  const card = request({ names: [], grant_service: "stripe", state: "granted", reason });

  const settled = credentialSettled(card);
  const finish = credentialFinish(card);
  const history = settledLabel({ kind: "credential", key: "credential:" + card.id, request: card }, []);

  assert.equal(settled, "Granted stripe to add-billing. " + reason);
  assert.deepEqual(finish, { heading: "Granted", label: settled });
  assert.equal(history, settled);
});

test("a settled request says which names were saved for which project, or why it closed", () => {
  assert.equal(credentialSettled(request({ state: "saved", saved: ["STRIPE_SECRET_KEY", "DATABASE_URL"] })), "Saved STRIPE_SECRET_KEY and DATABASE_URL for precisiondocs");
  assert.equal(credentialSettled(request({ state: "saved", saved: ["STRIPE_SECRET_KEY"] })), "Saved STRIPE_SECRET_KEY for precisiondocs");
  assert.equal(credentialSettled(request({ state: "expired", reason: "Nobody saved it within 24 hours." })), "Nobody saved it within 24 hours.");
  const outside = request({ state: "saved", existing: ["STRIPE_SECRET_KEY", "DATABASE_URL"] });
  assert.deepEqual(credentialFinish(outside), { heading: "Stored", label: "Stored STRIPE_SECRET_KEY and DATABASE_URL for precisiondocs outside the card" });
});

test("the card asks only for the names not saved yet", () => {
  assert.deepEqual(stillNeeded(request({ saved: ["DATABASE_URL"] })), ["STRIPE_SECRET_KEY"]);
  assert.deepEqual(stillNeeded(request()), ["STRIPE_SECRET_KEY", "DATABASE_URL"]);
});

// #3029: a name the scope held when the card was filed stays asked until its
// new value is saved, and one stored after filing, by any route, is done.
test("the card asks for a name held at filing and not for one stored after it", () => {
  const stored = request({ existing: ["STRIPE_SECRET_KEY", "DATABASE_URL"], held: ["DATABASE_URL"] });
  assert.deepEqual(stillNeeded(stored), ["DATABASE_URL"]);
  assert.equal(storedHow(stored, "STRIPE_SECRET_KEY"), "stored outside the card");
  assert.equal(storedHow(request({ saved: ["STRIPE_SECRET_KEY"] }), "STRIPE_SECRET_KEY"), "pasted on the card");
});

test("a request says what it asks in one line, naming its names and its project", () => {
  assert.equal(credentialAsk(request({ names: ["STRIPE_SECRET_KEY"] })), "Paste STRIPE_SECRET_KEY for precisiondocs");
  assert.equal(credentialAsk(request()), "Paste STRIPE_SECRET_KEY and DATABASE_URL for precisiondocs");
  assert.equal(credentialAsk(request({ names: ["A", "B", "C"] })), "Paste A, B and C for precisiondocs");
  assert.equal(credentialAsk(request({ saved: ["STRIPE_SECRET_KEY"] })), "Paste DATABASE_URL for precisiondocs");
});

test("the card's heading names a single credential and counts several, and stays the same as he stores row after row", () => {
  assert.equal(credentialHeading(request({ names: ["STRIPE_SECRET_KEY"] })), "Paste STRIPE_SECRET_KEY for precisiondocs");
  assert.equal(credentialHeading(request()), "Paste 2 credentials for precisiondocs");
  assert.equal(credentialHeading(request({ saved: ["STRIPE_SECRET_KEY"] })), "Paste 2 credentials for precisiondocs");
  assert.equal(credentialHeading(request({ state: "saved", saved: ["STRIPE_SECRET_KEY", "DATABASE_URL"] })), "Paste 2 credentials for precisiondocs");
});

test("a step in the card's header starts with a capital", () => {
  assert.equal(stepText("reveal the test secret key and copy it"), "Reveal the test secret key and copy it");
  assert.equal(stepText("  Sign in to the PrecisionDocs account "), "Sign in to the PrecisionDocs account");
});

test("a request's link shows its site and page, without the scheme", () => {
  assert.equal(linkLabel("https://dashboard.stripe.com/test/apikeys"), "dashboard.stripe.com/test/apikeys");
  assert.equal(linkLabel("https://supabase.com/dashboard/"), "supabase.com/dashboard");
  assert.equal(linkLabel("https://resend.com"), "resend.com");
});

// CEO decision 3624: Run and the card behave the same. A stored name is typed
// again only when he confirms replacing it.
test("the terminal types the names the scope does not hold, and a stored one only once he confirms replacing it", () => {
  const held = request({ existing: ["DATABASE_URL"], held: ["DATABASE_URL"] });
  assert.deepEqual(terminalNames(held, []), ["STRIPE_SECRET_KEY"]);
  assert.deepEqual(terminalNames(held, ["DATABASE_URL"]), ["STRIPE_SECRET_KEY", "DATABASE_URL"]);
  assert.deepEqual(terminalNames(request({ existing: ["DATABASE_URL"], held: ["DATABASE_URL"], saved: ["STRIPE_SECRET_KEY"] }), []), []);
  assert.deepEqual(terminalNames(request({ saved: ["DATABASE_URL"] }), []), ["STRIPE_SECRET_KEY"]);
});

test("the terminal command is the exact goblins auth store line, quoting a scope a shell would split", () => {
  assert.equal(storeCommand("precisiondocs", "STRIPE_SECRET_KEY"), "goblins auth store --project precisiondocs STRIPE_SECRET_KEY");
  assert.equal(storeCommand("Acme Shop (old)", "STRIPE_SECRET_KEY"), 'goblins auth store --project "Acme Shop (old)" STRIPE_SECRET_KEY');
});

test("a format hint warns about a value of the wrong kind and advises on one it names, never blocking", () => {
  const hint = { name: "STRIPE_SECRET_KEY", prefixes: ["sk_", "rk_"], warn: [{ prefix: "sk_live_", say: "Use a restricted rk_live_ key." }] };
  assert.deepEqual(valueWarnings(hint, ""), []);
  assert.deepEqual(valueWarnings(hint, "rk" + "_test_abc"), []);
  assert.deepEqual(valueWarnings(hint, "pk" + "_test_abc"), ["Expected to start with sk_ or rk_"]);
  assert.deepEqual(valueWarnings(hint, "sk" + "_live_abc"), ["Use a restricted rk_live_ key."]);
  assert.deepEqual(valueWarnings(undefined, "anything"), []);
});

test("a card says where its values go, which services also read a row, and how each was stored, naming the vault and the env file", () => {
  assert.equal(whereItGoes(request()), "Goes to the precisiondocs vault for its goblins");
  assert.equal(whereItGoes(request({ env_file: ".env.docker.local" })), "Goes to the precisiondocs vault for its goblins, and into .env.docker.local");
  assert.equal(readersOf(request({ services: { STRIPE_SECRET_KEY: ["stripe", "billing"] } }), "STRIPE_SECRET_KEY"), "Also read by the stripe and billing services");
  assert.equal(readersOf(request({ services: { STRIPE_SECRET_KEY: ["stripe"] } }), "STRIPE_SECRET_KEY"), "Also read by the stripe service");
  assert.equal(readersOf(request(), "DATABASE_URL"), "");
  assert.equal(storedHow(request({ saved: ["DATABASE_URL"] }), "DATABASE_URL"), "pasted on the card");
  assert.equal(storedHow(request({ saved: ["DATABASE_URL"], typed: ["DATABASE_URL"], written: ["DATABASE_URL"], env_file: ".env" }), "DATABASE_URL"), "typed in the terminal, set in .env");
  assert.equal(storedHow(request({ saved: ["STRIPE_TEST_SECRET_KEY"], fetched: ["STRIPE_TEST_SECRET_KEY"] }), "STRIPE_TEST_SECRET_KEY"), "fetched from the page");
});

test("a card offers to fetch the keys a reviewed page reads, saying where from and that no agent sees them", () => {
  const fetch = { provider: "Stripe", login: "PrecisionDocs", names: ["STRIPE_TEST_SECRET_KEY", "STRIPE_TEST_PUBLISHABLE_KEY"], state: "", reason: "" };
  assert.equal(fetchOffer(fetch), "The fleet can read both keys from Stripe's test key page with the PrecisionDocs login, straight into the vault. No agent sees them.");
  assert.equal(fetchOffer({ ...fetch, names: ["STRIPE_TEST_SECRET_KEY"] }), "The fleet can read STRIPE_TEST_SECRET_KEY from Stripe's test key page with the PrecisionDocs login, straight into the vault. No agent sees it.");
  assert.equal(fetchOffer({ ...fetch, provider: "Resend", names: ["RESEND_API_KEY", "RESEND_AUDIENCE", "RESEND_DOMAIN"] }), "The fleet can read the 3 keys from Resend's key page with the PrecisionDocs login, straight into the vault. No agent sees them.");
});

test("values are typed only on the board on this PC", () => {
  for (const host of ["127.0.0.1", "localhost", "[::1]"]) assert.equal(onThisMachine(host), true, host);
  for (const host of ["pc.example.ts.net", "100.101.102.103", "goblins.local", "board.localhost"]) assert.equal(onThisMachine(host), false, host);
});

test("a new request alerts once, naming who asks and what, and opens its card", () => {
  const filed = request({ names: ["STRIPE_SECRET_KEY"] });
  const alerts = boardAlerts(board([]), board([filed]));
  assert.deepEqual(alerts.map(({ key, speaker, text, item }) => ({ key, speaker, text, item })), [
    { key: "credential:" + filed.id + "@" + filed.created_at, speaker: "Add Stripe billing", text: "Add Stripe billing asks: Paste STRIPE_SECRET_KEY for precisiondocs", item: "credential:" + filed.id },
  ]);
  const [ceo] = boardAlerts(board([]), board([{ ...filed, by: "ceo", task: "" }]));
  assert.equal(ceo.speaker, "CEO");
  assert.equal(ceo.text, "The CEO asks: Paste STRIPE_SECRET_KEY for precisiondocs");
  assert.deepEqual(boardAlerts(board([filed]), board([filed])), [], "a request already there alerts nothing");
});

test("a request's alert has nothing left to open once the request is saved or expired", () => {
  const filed = request({ names: ["STRIPE_SECRET_KEY"] });
  const [alert] = boardAlerts(board([]), board([filed]));
  assert.equal(outlived(alert, board([filed])), false, "an open request still has its card");
  assert.equal(outlived(alert, board([{ ...filed, state: "saved", saved: ["STRIPE_SECRET_KEY"] }])), true);
  assert.equal(outlived(alert, board([{ ...filed, state: "expired" }])), true);
  assert.equal(outlived(alert, board([])), false, "a request the snapshot does not hold is not known to be closed");
});

test("the CEO bar counts an open request as waiting on the Overlord, and a saved one no longer", () => {
  assert.deepEqual(ceoSummary(board([request({ names: ["STRIPE_SECRET_KEY"] })])), { waiting: 1, line: "1 goblin at work." });
  assert.equal(ceoSummary(board([request({ state: "saved", saved: ["STRIPE_SECRET_KEY"] })])).waiting, 0);
});

test("a request waits on the Overlord until it closes, and its terminal is part of its card, not an item of its own", () => {
  const filed = request({ names: ["STRIPE_SECRET_KEY"] });
  const terminal = { id: "credential-1", title: "Type STRIPE_SECRET_KEY", state: "running", created_at: "2026-10-01T03:01:00Z", credential_request: filed.id } as Run;
  assert.deepEqual(waitingItems(board([filed], [terminal])).map((item) => item.key), ["credential:" + filed.id]);
  assert.deepEqual(waitingItems(board([{ ...filed, state: "saved" }])), []);
  assert.deepEqual(waitingItems(board([{ ...filed, state: "expired" }])), []);
});

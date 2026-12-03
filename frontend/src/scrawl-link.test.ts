import assert from "node:assert/strict";
import { test } from "node:test";
import { scrawlLink } from "./scrawl-link.ts";

// Issue #3236: a review link opens through the board on this PC too, so a
// closed review shows its last version read-only instead of "Session ended".
test("review links on this PC and the phone open through the board; other links stay intact", () => {
  const phone = { protocol: "https:", hostname: "pc.example.ts.net" } as Location;
  const local = { protocol: "http:", hostname: "127.0.0.1" } as Location;
  const review = "http://127.0.0.1:4387/session/existing?mode=notes#answer";
  const routed = "/api/scrawl-link?url=" + encodeURIComponent(review);
  assert.equal(scrawlLink(review, phone), routed);
  assert.equal(scrawlLink(review, local), routed);
  assert.equal(scrawlLink("http://localhost:4387/session/existing", local), "/api/scrawl-link?url=" + encodeURIComponent("http://localhost:4387/session/existing"));
  for (const url of ["https://example.org/session/one", "http://127.0.0.1:4387/api/remote", "http://elsewhere.example:4387/session/one"]) assert.equal(scrawlLink(url, phone), url);
  for (const url of ["https://pc.example.ts.net:4388/session/one", "http://192.0.2.20:4387/session/one", "http://127.0.0.1:4387/artifact/one"]) assert.equal(scrawlLink(url, local), url);
});

---
name: self-review
description: Use before you push or land your own change, on any harness. Audit your whole diff for correctness, security and regression defects and broken project rules, prove each finding against the code, and fix the real ones in your branch.
---

# Self-review

The one review your change gets before GitHub's checks judge its pull request, or before a local-only change is landed.
It is no gate: you run it, you fix what it finds, and nothing waits on it.

## When

Once per push of your own work, or once before a local-only change is landed, after the tests your change touches pass.
Run it again only when a fix it led to is itself large.

## Steps

1. Take the whole change: fetch origin, then diff the repository's default branch on origin against your branch with three dots, and read `git status` for anything not yet committed.
2. Read the diff once, top to bottom, against your brief's words.
   Revert each change the brief did not ask for, or say in the pull request, or the report of local-only work, why it is needed.
3. Where your harness has its own code-review skill, run it at high effort on your branch: it does steps 4 and 5 with more reviewers.
   Then go on at step 6 with its findings.
4. Hunt for defects in this order, and write each candidate as a concrete failure: this input or state gives this wrong result.
   - Correctness: a wrong result, a crash, an empty, null, boundary or error path, a race, a leak, or a loop or wait with no cap.
   - Security: a secret in code, logs or output, outside input used unchecked in a command, query, path or page, or a permission checked only in the interface.
   - Regressions: every caller of what you changed, a format or contract another part reads, and docs, comments and tests your change makes untrue.
   - Project rules: what the repository's instruction files require of a change like this one.
5. Prove each candidate by reading the code it rests on, its callers and what it calls, and drop one you cannot tie to a concrete failure.
6. Fix every real defect in your branch, each bug with a test that fails without the fix, and run that test 3 times in a row with no retry.
   Wording, style and docs notes are yours to take or leave and never hold the push.
7. Say in the pull request body, or the report of local-only work, under what you checked, what the audit found, what you fixed, and what you left and why.

## Not this skill's work

- It starts no gate run, takes no turn in the heavy-run line and waits for no other reviewer.
- It never merges: a pull request merges on the Supreme Overlord's word.

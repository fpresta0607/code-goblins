## Cache trimming and disk reports

- `caches` is trimmed back under `caches_cap_gb` with each tool's own prune (`uv cache prune`, `pnpm store prune`, `npm cache verify`, `go clean -cache`, `go clean -modcache`), the tool used longest ago first; Playwright's browsers are measured and never deleted.
  Under the clean mark the cap is `caches_tight_cap_gb`, or `caches_cap_gb` when that is lower.
  First the sweep removes the entries of Go's build cache that Go has not used for a day, or for an hour under the clean mark, one by one, as Go's own daily trim does, which runs beside other builds, so this needs no turn in the line.
  Under the clean mark, Go's build and module caches are left out of the trim, the build cache's entries and both prunes, while a Go command runs on the machine, a build or a test that trimming them can break, and while the process list cannot say none does; the sweep notes it.
  Go's two prunes delete their whole cache, so each prune starts only while the machine's heavy line has one slot that no run holds or waits for, and runs as `goblins gate turn --as "the janitor, pruning the <tool> cache" --wait 30s -- <prune>`, whose turn no run that waits its turn builds beside, and which the line reclaims if it dies.
  A run that takes the line between that read and the prune's turn keeps the prune waiting 30 seconds at most, after which it runs nothing and the sweep trims no further, leaving the rest to the next sweep.
  The removal of the home's old caches after a move to a Dev Drive starts each folder only while the line is free the same way, though a run that takes its turn once a removal has started is not stopped.
  A sweep that finds the line not free, or a line of two slots, deletes no more and leaves the rest to the next sweep.
  It notes why, and `goblins runtime` shows the sweep's notes.
  A run outside the line, as a test run by name, is not seen and can build beside a prune.
- A bucket holding an entry the sweep cannot read, as a folder another account owns, is named under `goblins runtime`'s table of buckets, since its size, and the home's, is then only what could be counted.
  The sweep notes when the caches could not all be read, as their size against `caches_cap_gb` is then a lower bound.
- It measures the gate's home, where the gate keeps the repositories it gates and a checkout for each run: the folder the gate runs from, and the gate's folder on the Dev Drive when that is another, as a home moved there by hand reaches it through junctions.
  The gate's own daemon trims that home, and the janitor removes only the fleet's temporary leaks in its `tmp` and what earlier moves of it left on the Dev Drive, as the bullets above say; the `disk_low` wake shows what it holds beside the home's buckets, and `goblins runtime` shows it by folder.
  It counts, in the folder the gate runs from, the checkouts of runs the gate's database records as completed whose `worktree.retention`, 24 hours unless its `config.yaml` says otherwise, counted from when each was last written, ended before a gate run last finished, apart under a repository folder that is a junction, which the gate's reaper skips, and under one of its own; a failed or cancelled run's checkout the gate may keep on purpose, for work it could still continue, and is not counted.
  The gate's reaper runs at its daemon's start and as each run finishes, never on a timer, so a checkout whose retention ended after the last run finished, as after a quiet night, is one the reaper has not had a turn at yet and is not counted.
  A `worktree.retention` of `unlimited` or 0 keeps every checkout, and then none is counted.
  The supervisor raises one `disk` wake, `gate_growth`, naming each cause, when it finds one it had not woken for, and again only after a pass finds that cause gone and a later one finds it back.
  It files the junction cause as a root issue on the gate's repository, whose dedup turns a repeat into a dated comment on the open issue.
  A completed run's checkout under the gate's own folder is one the gate's current source removes itself, so the wake says to check the installed gate's version and its daemon log, and to file what that shows.
- A live goblin whose worktrees or scratch folder the last pass, made since the task was first spawned, measured over `goblin_disk_gb` is told once, by the supervisor, while its terminal runs, to clear what it can rebuild and keep every file its reports, cards and questions name, and all uncommitted work.
  A paused goblin is told once it runs again, a later task under the same id is told again, and a send that reaches no terminal is tried on the next two readings and then reported.
  The fleet never removes a live or paused task's worktree or scratch folder on its own.
- It reports, and wakes the CEO with an `orphan` wake when it reports something it had not reported before: a worktree no task records, a new folder or file in the projects root that is no checkout, a retired task's folder it would not trim, and a `data` folder over 200 MB.
  The report of a `data` folder over 200 MB names its five largest folders and why filing leaves each where it is.
  It reports `data/backlog.md` too when its sections but `## Queued`, `## Parked`, `## In flight` and `## Done` that hold no open row pass 64 KB, with their size and five largest sections: history, which belongs in `data/archive/backlog-history.md`.
  It moves none of it, since such a section can hold open work written as prose, which belongs in a row.
- It names, and never ends, the processes nothing proves the fleet's own: a browser bridge with no mark whose parent is gone, and a gate agent's process whose gate is gone.
  They reach you as one `orphan` wake for all of them, raised once for each process, with its pid, its age, the memory of its tree and its command, with the value of any argument named as a secret left out.
  End by pid what is the fleet's leftover and leave what is the Overlord's.
  Nothing about the sweep is shown to him.

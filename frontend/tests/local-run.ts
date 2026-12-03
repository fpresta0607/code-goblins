import { existsSync } from "node:fs";
import path from "node:path";

// The Playwright options that take no value, so an argument after one of them
// is a test filter, not its value.
const FLAGS = new Set(["--debug", "--fail-on-flaky-tests", "--forbid-only", "--fully-parallel", "--headed", "--ignore-snapshots", "--last-failed", "--list", "--no-deps", "--pass-with-no-tests", "--quiet", "--ui", "-x"]);

// localRunRefusal says why a browser run with the arguments args, those after
// playwright test, may not start outside CI, or "" when it may. The whole
// suite runs only in CI: CI runs it on a pull request that reaches the board
// and on every merge train, so a run at a desk names spec files that exist
// under the working folder, root or root's tests folder, and never holds the
// shared machine for the whole suite. A run filtered only by project, grep,
// last failure or --only-changed, or a --ui session, can run the whole suite
// too, so each needs its spec files named. --list runs nothing, so it may
// always start.
export function localRunRefusal(args: string[], root: string): string {
  if (args.includes("--list")) return "";
  const filters: string[] = [];
  let isOptionValue = false;
  let isProject = false;
  for (const [index, arg] of args.entries()) {
    if (arg === "--") {
      filters.push(...args.slice(index + 1));
      break;
    }
    if (arg.startsWith("-")) {
      // -j2 carries its value, as --workers=2 does.
      isOptionValue = !arg.includes("=") && !/^-[^-]./.test(arg) && !FLAGS.has(arg);
      isProject = arg === "--project";
    } else if (!isOptionValue) {
      filters.push(arg);
    } else if (!isProject) {
      isOptionValue = false;
    }
  }
  const isNamed = filters.length > 0 && filters.every((filter) => {
    const file = filter.replace(/:\d+(?::\d+)?$/, "");
    return /\.spec\.tsx?$/.test(file) && [path.resolve(file), path.resolve(root, file), path.resolve(root, "tests", file)].some((candidate) => existsSync(candidate));
  });
  if (isNamed) return "";
  return "The whole browser suite runs only in CI, where GitHub's checks run it. Here, name the spec files your change touches, such as npx playwright test tests/afk.spec.ts.";
}

import type { Disk, Gpu, GpuAdapter, Memory, PauseCondition, Processors, Snapshot, Task } from "./types";
import { queuedTasks } from "./workflow.ts";
import { pausedWithParent, waitStatus } from "./task-words.ts";

const gigabytes = (bytes: number) => Math.round(bytes / 2 ** 30 * 10) / 10;

// Free memory to one decimal, rounded down, so memory just under a mark never
// reads as the mark itself.
export function freeGigabytes(bytes: number): string {
  return (Math.floor(bytes / 2 ** 30 * 10) / 10).toFixed(1);
}

// A start needs both free memory and free commit (memory plus page file) to
// reach the marks, so the meter shows whichever is shorter, memory on a tie:
// how much of it is free, and out of how much. A machine that reports no
// commit limit has not reported commit, so memory alone decides.
export function tighter(memory: Memory): { isCommit: boolean; free: number; total: number } {
  return memory.commit_limit > 0 && memory.commit_available < memory.available
    ? { isCommit: true, free: memory.commit_available, total: memory.commit_limit }
    : { isCommit: false, free: memory.available, total: memory.total };
}

// The memory meter's label: what it counts, memory or commit, in words of one
// length, and the other, which the label keeps room for, so the line keeps its
// size as the tighter changes (#3393).
export function memoryLabel(memory: Memory): { shown: string; other: string } {
  return tighter(memory).isCommit ? { shown: "Commit free", other: "Memory free" } : { shown: "Memory free", other: "Commit free" };
}

// What commit is, for the memory bar's tip while the meter shows it.
export function commitLine(memory: Memory): string {
  return tighter(memory).isCommit ? "Commit is memory plus page file, the tighter of the two now." : "";
}

// A bar's fill as the style that scales it from the bar's full width, so it
// moves on the compositor with no layout or paint (#1716): a whole percent,
// rounded down as the readings are, so a change too small to see moves and
// redraws nothing (#3393), and at least one for any reading above none, so a
// nearly empty bar keeps its sliver; taking twelve figures first drops only a
// product's rounding error. Its corners are drawn as many times wider as the
// scale narrows them, so its ends stay as round as the 8 px bar's, 4 px across.
export function fillStyle(percent: number): { transform: string; borderRadius?: string } {
  const share = (percent > 0 ? Math.max(1, Math.floor(Number(percent.toPrecision(12)))) : 0) / 100;
  return share > 0 ? { transform: `scaleX(${share})`, borderRadius: `${Number((4 / share).toFixed(2))}px / 4px` } : { transform: "scaleX(0)" };
}

// The memory meter at the head of Tasks: the supervisor starts the next
// queued task, or resumes a paused goblin whose pause cleared, once memory
// reaches the mark and a new goblin's session leaves the machine's heavy line
// the floor it keeps for its next test run, and nothing starts under the
// floor.
export function meterState(memory: Memory): { tone: "ready" | "waiting" | "under"; text: string } {
  const { isCommit, free } = tighter(memory);
  if (free < memory.floor) return { tone: "under", text: `Under the ${gigabytes(memory.floor)} GB floor: nothing starts until ${isCommit ? "commit" : "memory"} frees.` };
  if (free < memory.next) return { tone: "waiting", text: `The next task starts at ${gigabytes(memory.next)} GB free.` };
  const hold = slotHold(memory);
  if (hold) return { tone: "waiting", text: hold };
  return { tone: "ready", text: "Enough memory for the next task" };
}

// Why nothing starts by itself while memory reaches the mark: a new goblin's
// session would leave the machine's heavy line short of the floor it keeps
// for its next test run (internal/supervisor/capacity.go), or empty when one
// may.
function slotHold(memory: Memory): string {
  return memory.slot_hold && tighter(memory).free >= memory.next ? `Nothing starts by itself, keeping the test slots open: ${memory.slot_hold}.` : "";
}

// A resource's figures as percents of a bar that spans its whole range, so a
// bar's fill is the share the figure beside it is of the resource (the
// Overlord, 2026-12-03: "all pill should be scaleld visually absed on range
// of resoruce").
const percentOf = (range: number) => (bytes: number) => Math.min(100, Math.max(0, bytes / range * 100));

// What a bar whose range was not read says in its tip: it draws no fill
// rather than a guessed one.
const UNREAD_RANGE = "was not read, so the bar shows no fill.";

// The memory bar spans the machine's memory, or its commit limit while commit
// is shown: the fill and both marks as percents of the bar, or null when the
// machine did not report its memory.
export function meterScale(memory: Memory): { fill: number; floor: number; next: number } | null {
  const { free, total } = tighter(memory);
  if (total <= 0) return null;
  const percent = percentOf(total);
  return { fill: percent(free), floor: percent(memory.floor), next: percent(memory.next) };
}

// What the memory bar's two marks mean, or that its range was not read, for
// its tip, and why nothing starts by itself while memory reaches the mark.
export function memoryMarks(memory: Memory): string {
  const marks = meterScale(memory) ? `Red mark: the ${gigabytes(memory.floor)} GB floor. Nothing starts under it. White mark: ${gigabytes(memory.next)} GB, where the next task starts.` : `Total memory ${UNREAD_RANGE}`;
  return [marks, slotHold(memory), guardAction(memory)].filter(Boolean).join(" ");
}

// What the memory guard last did about a reading under the floor, when (local
// time, HH:MM) and with how much free memory it read, or empty before it has
// acted.
export function guardAction(memory: Memory): string {
  const { guard } = memory;
  if (!guard) return "";
  const at = new Date(guard.at);
  const time = `${String(at.getHours()).padStart(2, "0")}:${String(at.getMinutes()).padStart(2, "0")}`;
  return `The memory guard last acted at ${time} with ${freeGigabytes(Math.min(guard.available, guard.commit_available))} GB free: ${guard.action}.`;
}

// What a start or a resume needs while memory or commit is under the mark,
// naming commit when it is the tighter, or empty when both reach it.
export function memoryBlock(memory: Memory | null): string {
  if (!memory) return "";
  const { isCommit, free } = tighter(memory);
  return free < memory.next ? `${gigabytes(memory.next)} GB ${isCommit ? "of commit " : ""}free to keep the ${gigabytes(memory.floor)} GB floor` : "";
}

// Gigabytes to one decimal, to the nearest, for how much an app or a pool
// holds.
const held = (bytes: number) => (bytes / 2 ** 30).toFixed(1);

// The apps holding the most commit, in one line, while commit is the tighter.
export function holdersLine(memory: Memory): string {
  if (!tighter(memory).isCommit || !memory.holders.length) return "";
  return "Most commit: " + memory.holders.map((holder) => `${holder.name} ${held(holder.commit)} GB`).join(", ");
}

// How much the kernel's paged and nonpaged pools hold together: memory
// Windows keeps for drivers, which no goblin can use and only a restart of
// the PC gives back once a driver leaks it.
export const kernelPools = (memory: Memory) => memory.paged_pool + memory.nonpaged_pool;

// Whether the pools are past the line measured on this PC, past which free
// memory can no longer hold the fleet and the CEO's panel offers Restart PC
// (internal/supervisor/pc_restart.go). A snapshot that names no line is not.
export function isPastPoolLine(memory: Memory | null): boolean {
  return !!memory && memory.pool_line > 0 && kernelPools(memory) >= memory.pool_line;
}

// The pools' meter under the memory meter: red past the line.
export function poolState(memory: Memory): { tone: "ready" | "under"; text: string } {
  return isPastPoolLine(memory)
    ? { tone: "under", text: `Windows holds ${held(kernelPools(memory))} GB of memory for itself, past the ${held(memory.pool_line)} GB line: Restart PC in the CEO's panel frees it.` }
    : { tone: "ready", text: `Windows holds ${held(kernelPools(memory))} GB of memory for itself, under the ${held(memory.pool_line)} GB line.` };
}

// The pools' bar spans the machine's memory, which they hold part of: the
// fill and the mark as percents of the bar, or null when the machine did not
// report its memory.
export function poolScale(memory: Memory): { fill: number; line: number } | null {
  if (memory.total <= 0) return null;
  const percent = percentOf(memory.total);
  return { fill: percent(kernelPools(memory)), line: percent(memory.pool_line) };
}

// A tag's growth in megabytes under a gigabyte, so a young leak reads as more
// than nothing.
const grown = (bytes: number) => bytes < 2 ** 30 ? `${Math.round(bytes / 2 ** 20)} MB` : `${held(bytes)} GB`;

// What the pools' bar shows, for its tip: each pool, the line, and the pool
// tags that grew most since the sign-in began, which name what leaks.
export function poolMarks(memory: Memory): string {
  const growth = memory.pool_growth.map((tag) => `${tag.tag.trim()} ${grown(tag.grown)} ${tag.pool}`).join(", ");
  if (!poolScale(memory)) return `Total memory ${UNREAD_RANGE} Paged ${held(memory.paged_pool)} GB, nonpaged ${held(memory.nonpaged_pool)} GB.` + (growth ? ` Grew most since sign-in: ${growth}.` : "");
  return `Paged ${held(memory.paged_pool)} GB, nonpaged ${held(memory.nonpaged_pool)} GB. Red mark: ${held(memory.pool_line)} GB, past which free memory cannot hold the fleet and the CEO's panel offers Restart PC.` + (growth ? ` Grew most since sign-in: ${growth}.` : "");
}

// One drive's free space and size beside the floor and the mark.
export type DiskReading = Pick<Disk, "free" | "total" | "floor" | "wake">;

// The disk meter under the memory meter: under the floor no goblin or gate
// test run starts, and under the lower mark the CEO is woken.
export function diskState(disk: DiskReading): { tone: "ready" | "waiting" | "under"; text: string } {
  if (disk.free < disk.wake) return { tone: "under", text: `Under the ${gigabytes(disk.wake)} GB mark: the CEO is woken, and nothing starts until disk frees.` };
  if (disk.free < disk.floor) return { tone: "waiting", text: `Under the ${gigabytes(disk.floor)} GB floor: no goblin or gate test run starts until disk frees.` };
  return { tone: "ready", text: "Enough disk for the next start." };
}

// What the disk bar's two marks mean, or that the drive's size was not read,
// for its tip.
export function diskMarks(disk: DiskReading): string {
  if (!diskScale(disk)) return `The drive's size ${UNREAD_RANGE}`;
  return `Red mark: ${gigabytes(disk.wake)} GB, where the CEO is woken. White mark: the ${gigabytes(disk.floor)} GB floor. No goblin or gate test run starts under it.`;
}

// The disk bar spans the whole drive: the fill and both marks as percents of
// the bar, or null when the drive's size was not read.
export function diskScale(disk: DiskReading): { fill: number; wake: number; floor: number } | null {
  if (disk.total <= 0) return null;
  const percent = percentOf(disk.total);
  return { fill: percent(disk.free), wake: percent(disk.wake), floor: percent(disk.floor) };
}

const wholePercent = (share: number) => Math.floor(Math.min(1, Math.max(0, share)) * 100);
const tenths = (value: number) => Math.round(value * 10) / 10;

// The cores the CPU meter counts: the performance cores, or all of them on a
// processor with cores of one kind.
const countedCores = (processors: Processors) => processors.efficiency_cores > 0 ? "performance cores" : "cores";

// How many of cores sit free at a free share, to one decimal, rounded down so
// cores just under a mark never read as the mark itself; taking twelve
// figures first drops only the rounding error of the product, so a share such
// as 0.57 of 10 reads 5.7, not 5.6.
const freeCoreCount = (share: number, cores: number) => Math.floor(Number((Math.min(1, Math.max(0, share)) * cores * 10).toPrecision(12))) / 10;

// A count of cores to one decimal, as a person says it: "1 core", "2.5 cores".
export function coreCount(cores: number): string {
  const shown = tenths(cores);
  return `${shown} ${shown === 1 ? "core" : "cores"}`;
}

// The CPU meter's reading: the counted cores free, out of how many there are,
// with performance cores short as P-cores so the line fits a phone's width.
export function freeCores(processors: Processors): string {
  return `${freeCoreCount(processors.free, processors.performance_cores)} of ${processors.performance_cores} ${processors.efficiency_cores > 0 ? "P-cores" : "cores"}`;
}

// The CPU meter under the disk meter: under the mark the supervisor starts
// no goblin by itself, so the Overlord's own apps keep room.
export function processorState(processors: Processors): { tone: "ready" | "waiting"; text: string } {
  if (processors.free < processors.next) return { tone: "waiting", text: `Under ${tenths(processors.next * processors.performance_cores)} of the ${processors.performance_cores} ${countedCores(processors)} free: the supervisor starts no goblin by itself until they free.` };
  return { tone: "ready", text: "Enough processor for the next start." };
}

// The CPU bar spans every counted core: the fill and the mark as percents.
export function processorScale(processors: Processors): { fill: number; next: number } {
  return { fill: wholePercent(processors.free), next: wholePercent(processors.next) };
}

// What the CPU bar shows and what its mark means, for its tip: the cores by
// kind and how many of each kind were busy, and the apps that used the most
// processor with the cores each used.
export function processorMarks(processors: Processors): string {
  const busy = (share: number, cores: number) => tenths(cores - freeCoreCount(share, cores));
  const parts = [`${processors.performance_cores} ${countedCores(processors)}, ${busy(processors.free, processors.performance_cores)} busy.`];
  if (processors.efficiency_cores > 0) parts.push(`${processors.efficiency_cores} efficiency cores, ${busy(processors.efficiency_free, processors.efficiency_cores)} busy.`);
  if (processors.busiest.length > 0) parts.push(`Most used by ${processors.busiest.map((app) => `${app.name} (${coreCount(app.cores)})`).join(" and ")}.`);
  parts.push(`White mark: ${coreCount(processors.next * processors.performance_cores)} free, where the next task starts by itself.`);
  return parts.join(" ");
}

// The GPU meter shows the graphics adapter with the most memory of its own,
// the one the Overlord's apps draw on (an adapter built into the processor
// borrows the machine's memory instead), or none when no adapter has any.
export function gpuShown(gpu: Gpu): GpuAdapter | null {
  const shown = gpu.adapters.reduce<GpuAdapter | null>((most, adapter) => !most || adapter.memory > most.memory ? adapter : most, null);
  return shown && shown.memory > 0 ? shown : null;
}

// An adapter's own memory free, rounded down as free memory is, out of all of it.
export function gpuFreeMemory(adapter: GpuAdapter): string {
  return `${freeGigabytes(adapter.memory - adapter.memory_used)} of ${gigabytes(adapter.memory).toFixed(1)} GB`;
}

// How far the GPU bar fills: the share of the adapter's own memory free.
export function gpuFill(adapter: GpuAdapter): number {
  return Math.min(100, Math.max(0, (adapter.memory - adapter.memory_used) / adapter.memory * 100));
}

// Each graphics adapter's own memory free, with the app holding most of it,
// for the GPU bar's tip.
export function gpuMarks(gpu: Gpu): string {
  return gpu.adapters.map((adapter) => {
    if (adapter.memory <= 0) return `${adapter.name} has no memory of its own.`;
    const held = gigabytes(adapter.busiest_memory);
    return `${adapter.name}: ${gpuFreeMemory(adapter)} free${adapter.busiest ? `, most held by ${adapter.busiest} (${held > 0 ? `${held.toFixed(1)} GB` : "under 0.1 GB"})` : ""}.`;
  }).join(" ");
}

// What a start or a resume needs while the disk is under the floor, or empty
// when it is not or when free disk cannot be read, which no wait frees.
export function diskBlock(disk: Disk | null): string {
  return disk && disk.total > 0 && disk.free < disk.floor ? `${gigabytes(disk.floor)} GB of free disk (${freeGigabytes(disk.free)} GB free)` : "";
}

// Why a queued task's Start does nothing now, or empty when it starts it:
// its own start is under way, or the task waits on what its queue says. A
// Start clicked while another goblin starts or resumes, or while memory or
// disk is short, waits its turn on the supervisor, so one click starts it.
export function startBlock(task: Task): string {
  if (task.starting) return "Starting";
  return queueBlock(task);
}

// What a Start or Resume the Overlord clicked waits for while it waits its
// turn: memory or disk under the mark. Behind another goblin starting or
// resuming it says Starting or Resuming, so this is empty.
export function turnStatus(task: Task, memory: Memory | null, disk: Disk | null): string {
  if (!task.asked) return "";
  const verb = task.phase === "queued" ? "Starts" : "Resumes";
  if (memory && memoryBlock(memory)) return `${verb} at ${gigabytes(memory.next)} GB free`;
  return diskBlock(disk) ? verb + " once disk frees" : "";
}

// Why a queued task does not start whatever memory there is: it already
// finished, or its row waits for something that has not cleared.
export function queueBlock(task: Task): string {
  if (task.phase !== "queued") return "";
  return task.finished || waitStatus(task);
}

// A Start the supervisor accepted, and the revision from which every snapshot
// shows it rather than a failure of the task's last Start.
export interface AcceptedStart { id: string; revision: number }

// What the board does about an accepted Start: open the goblin's terminal once
// its session is up, stop waiting once a snapshot of this start shows it
// failed, and otherwise wait, as for an older snapshot that still carries the
// last Start's failure.
export function startOutcome(accepted: AcceptedStart, snapshot: Snapshot): "open" | "failed" | "wait" {
  const task = snapshot.tasks.find((candidate) => candidate.id === accepted.id);
  if (task?.generation) return "open";
  if (task?.start_error && snapshot.revision >= accepted.revision) return "failed";
  return "wait";
}

// The chip on the top queued task, the one the CEO starts next.
export function nextChip(memory: Memory | null): string {
  return memory && memoryBlock(memory) ? `Next at ${gigabytes(memory.next)} GB` : "Next up";
}

export interface NextUp { id: string; text: string; tone: "" | "waiting" | "defect" }

// The one card that says Next, by the supervisor's order for a free slot
// (internal/supervisor/scheduler.go): a reported production defect first;
// then a paused goblin whose pause has cleared, oldest pause first, which
// for a pause for memory is once memory is back; then the top of the queue
// that can start. A pause that waits on the Overlord, a pull request, a task,
// CI or a date still ahead holds no slot: the supervisor resumes it at the
// first reading after it clears. A queued task whose last start failed waits
// for its Start, so the supervisor passes over it too.
export function nextInOrder(snapshot: Snapshot, now: number): NextUp | null {
  const tone = memoryBlock(snapshot.memory) ? "waiting" : "";
  const queued = startable(snapshot);
  if (queued[0]?.priority === "production-defect") return { id: queued[0].id, text: "Production defect: jumps the queue", tone: "defect" };
  // The snapshot lists the goblins in the Overlord's In progress order, the
  // order the supervisor resumes them in.
  const resumable = snapshot.tasks.find((task) => isResumable(task, snapshot.tasks, now));
  if (resumable) return { id: resumable.id, text: "Next up", tone };
  return queued.length ? { id: queued[0].id, text: nextChip(snapshot.memory), tone } : null;
}

// The Waiting group top first, as its goblins resume: one resuming now or
// whose Resume the Overlord clicked, which the supervisor takes before any
// other; then each whose pause cleared or clears with memory, in his In
// progress order, the order the supervisor resumes them in, so Next up is
// first; then each paused until a time, earliest first; then each waiting on
// another task, a pull request, CI or a person, in his In progress order.
// tasks is the group in the snapshot's order. The Overlord, 2026-10-17:
// "whatever goblins are going to resume first are at the top".
export function resumeOrder(tasks: Task[], all: Task[], now: number): Task[] {
  const group = (task: Task) => {
    if (task.phase === "resuming" || task.asked) return 0;
    if (isResumable(task, all, now)) return 1;
    return Number.isNaN(resumesAt(task.lifecycle?.pause)) ? 3 : 2;
  };
  const byTime = (left: Task, right: Task) => group(left) === 2 ? resumesAt(left.lifecycle?.pause) - resumesAt(right.lifecycle?.pause) : 0;
  return [...tasks].sort((left, right) => group(left) - group(right) || byTime(left, right));
}

// Whether the supervisor resumes a paused goblin at the next free slot: its
// pause cleared or clears with memory, or it is a helper paused with its
// parent and its parent runs again.
function isResumable(task: Task, all: Task[], now: number): boolean {
  if (task.phase !== "paused" || !task.lifecycle?.pause) return false;
  const parent = pausedWithParent(task, all);
  return isClearing(task.lifecycle.pause, now) || !!parent && (!parent.lifecycle || parent.lifecycle.phase === "running");
}

// When a pause until a time clears, or NaN for a pause no clock clears.
function resumesAt(pause: PauseCondition | undefined): number {
  const [kind, target] = pause?.until.split(/:(.*)/s) || [];
  if (pause?.reason === "allowance") return Date.parse(pause.until);
  return pause?.reason === "dependency" && kind === "date" ? Date.parse(target) : NaN;
}

// The queued tasks the supervisor can start, in the order it starts them
// (internal/supervisor/scheduler.go): a reported production defect first, then
// the rest in the queue's order. A task held by what it waits on, or whose
// last start failed, is not among them.
function startable(snapshot: Snapshot): Task[] {
  const queued = queuedTasks(snapshot).filter((task) => !queueBlock(task) && !task.start_error);
  const defect = queued.find((task) => task.priority === "production-defect");
  return defect ? [defect, ...queued.filter((task) => task !== defect)] : queued;
}

// The Tasks column top first, as the supervisor starts them: every task it can
// start, in its order, so Next up is first, then every task held by what it
// waits on or by a failed start, in the queue's order. The Overlord, 2026-10-07:
// "for priority next up should be at the top of the column the positional
// should align with priority".
export function startOrder(snapshot: Snapshot): Task[] {
  const first = startable(snapshot);
  return [...first, ...queuedTasks(snapshot).filter((task) => !first.includes(task))];
}

// Whether a pause has cleared as far as the board sees it, or clears with
// memory alone.
function isClearing(pause: PauseCondition, now: number): boolean {
  const [kind, target] = pause.until.split(/:(.*)/s);
  if (pause.reason === "memory") return true;
  if (pause.reason === "allowance") return Date.parse(pause.until) <= now;
  return pause.reason === "dependency" && kind === "date" && Date.parse(target) <= now;
}

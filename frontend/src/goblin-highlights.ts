import { callWords } from "./call-words.ts";
import type { CallPicture } from "./conversation-pictures.ts";
import { taskStatus, type TaskStatus } from "./task-status.ts";
import { goblinName, taskName } from "./task-words.ts";
import { array, object, string, type Snapshot, type Task } from "./types.ts";

// The pictures goblins read, took or made as they work, as the supervisor
// lists them for the CEO's pane (/api/highlights): one group per working
// goblin, newest first, each picture screened there so none that could show a
// secret is ever named, and read back from the route the goblin's own chat
// reads it from.
export interface HighlightPicture { id: string; tool: string; name: string; at: string }
export interface Highlights { task: string; generation: string; conversation: string; pictures: HighlightPicture[] }

export function parseHighlights(value: unknown): Highlights[] {
  return array(object(value).goblins).map((each) => {
    const group = object(each);
    return {
      task: string(group.task), generation: string(group.generation), conversation: string(group.conversation),
      pictures: array(group.pictures).map((picture) => {
        const fields = object(picture);
        return { id: string(fields.id), tool: string(fields.tool), name: string(fields.name), at: string(fields.at) };
      }),
    };
  });
}

// A goblin's group as the pane draws it: the goblin by its name and title,
// its task's board title, its status as its card reads it, its pictures as a
// chat row's end draws them, and one line on what the newest one is.
export interface HighlightGroup { task: Task; name: string; title: string; status: TaskStatus; pictures: CallPicture[]; line: string }

// highlightGroups is the groups of the goblins the board shows in the
// generation the supervisor read, in the supervisor's order. A goblin that
// restarted since, or a task the board no longer shows, has none.
export function highlightGroups(listed: Highlights[], snapshot: Snapshot): HighlightGroup[] {
  return listed.flatMap((group) => {
    const task = snapshot.tasks.find((each) => each.id === group.task && each.generation === group.generation);
    if (!task || !group.pictures.length) return [];
    const pictures = group.pictures.map((picture) => {
      const words = callWords(picture.tool, false);
      const params = new URLSearchParams({ task: task.id, generation: task.generation, token: snapshot.instance, picture: picture.id, conversation: group.conversation });
      return { src: "/api/messages?" + params.toString(), verb: words.action ? words.verb + " · " + words.action : words.verb };
    });
    return [{ task, name: goblinName(task), title: taskName(task), status: taskStatus(task, snapshot), pictures, line: pictures[0].verb + " " + group.pictures[0].name }];
  });
}

import type { WhatsNewRelease } from "./whats-new.ts";

// What's New: one entry per release, newest first, written before its tag
// (CONTRIBUTING.md, Making a release). Each feature is one a person sees on the board: its
// title, one sentence, a big icon from Icon.tsx, a picture of a made-up example
// workspace under src/whats-new/<version>/ as webp, at most 40 KiB, and an
// example of what you type or click and what happens. A release's pictures
// together stay within 200 KiB. src/whats-new-releases.test.ts checks all of it.
export const RELEASES: WhatsNewRelease[] = [
  {
    version: "v0.5.23",
    date: "2026-12-04",
    features: [
      {
        title: "Home opens first",
        sentence: "The board opens on Home, your chat with the CEO, with the goblins at work in a row under it.",
        icon: "home",
        picture: "v0.5.23/home.webp",
        alt: "The top bar with the CEO in its middle and three goblins, Zeke, Ivy and Dex, in a row under it.",
        example: { action: "Open the board and type what to build", result: "The CEO answers on Home and its goblins start" },
      },
      {
        title: "Connectors in Settings",
        sentence: "The cog opens Settings, whose Connectors tab shows every server and plugin your goblins can use, by where it lives.",
        icon: "plug",
        picture: "v0.5.23/connectors.webp",
        alt: "Settings on its Connectors tab: a list of places on the left and the connectors that need a look on the right.",
        example: { action: "Click the cog, then Connectors", result: "Every connector, by this PC and by project" },
      },
      {
        title: "Another machine",
        sentence: "Pair another PC or a Linux server by its SSH address, and it runs goblins for this board.",
        icon: "screen",
        picture: "v0.5.23/machines.webp",
        alt: "Settings on its Devices tab: a connected machine with Restart and Leave, one out of reach, and the Add machine field.",
        example: { action: "In Settings, Devices, type you@machine and Add machine", result: "It joins the list and takes tasks" },
      },
      {
        title: "Hand off to the cloud",
        sentence: "Send a goblin's task to a cloud session, and its work comes back to the board when it is done.",
        icon: "cloud",
        picture: "v0.5.23/cloud-handoff.webp",
        alt: "A goblin's card that reads In the cloud, with Resume and Stop, and the prompt to paste into a cloud session.",
        example: { action: "Press Hand off on a goblin's card", result: "It reads In the cloud, with a prompt to copy" },
      },
      {
        title: "Answer in one press",
        sentence: "Every question leads with a short title, and each choice is one press or one number key away.",
        icon: "question",
        picture: "v0.5.23/answers.webp",
        alt: "A question in the Command Center with a short title, its recommended choice marked, and a choice for your own answer.",
        example: { action: "Press 1 on a question, then Send decision", result: "The CEO gets your answer as a small tile" },
      },
      {
        title: "Scheduled goblins",
        sentence: "A goblin waiting for a time opens to its schedule, and one choice changes when it runs.",
        icon: "clock",
        picture: "v0.5.23/schedule.webp",
        alt: "A scheduled goblin's panel saying when it runs and how long until then, with a choice to change the time.",
        example: { action: "Open a scheduled goblin, pick In 1 hour, Save", result: "It runs an hour from now" },
      },
    ],
  },
];

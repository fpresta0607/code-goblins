# Goblin highlights in the CEO chat

Issue #3409.
On 3 Dec 2026 the Overlord asked for the pictures goblins make and look at to reach him in the CEO chat pane, grouped by goblin, as observability rather than decisions.

## Where the pictures come from

A goblin's modern chat already reads its pictures from its own transcript: each tool call's result holds its pictures by id, and `GET /api/messages?task=<id>&generation=<gen>&picture=<id>&conversation=<c>&token=<t>` reads one back from the file the goblin's harness wrote.
The highlights read the same transcripts the same way, so nothing new is written, copied or sent anywhere: a picture stays where the goblin wrote it and the board reads it from there.

`GET /api/highlights?token=<t>` answers, for each live goblin whose session runs in a native terminal, the newest screened pictures of its newest page of messages: the picture's id, the conversation it belongs to, and the tool and subject of the call that holds it.
The board draws each one from the existing picture route, so the bytes take the same path they take in the goblin's own chat.

There is no new goblin command for sharing a picture.
A goblin already makes or reads every picture through a tool call, which its transcript records, so a command would add a second way in without adding a picture the transcript does not already hold.

## How the pane groups them

The CEO's chat pane, on Home and in the CEO's panel, shows a shelf above the conversation, outside its scroll, headed "Pictures from 2 goblins" with however many there are.
It holds one group per goblin, newest first, and never more than one: a busy goblin updates its own group and never adds rows to the CEO's conversation.
Each group shows the goblin's name and title, the task's board title, its phase as its card reads it, its newest pictures as the same thumbnails its modern chat draws at a row's end (`CallPictures`: three and a "+N"), and one line on the newest picture: the call's verb and the file's name.
A click opens the same picture viewer the chat uses, stepping through every picture on the shelf.
The shelf folds, and the board remembers whether it is folded, so on a phone it can take one line.
It reads again every 15 seconds while the pane shows and the tab is in view, and when the tab comes back into view.
Paused, failed and finished goblins have no group.

A picture raises no Command Center card, no wake and no notification, needs no answer, and types nothing into the CEO's session: the shelf is drawn by the board alone.

## The screening

A picture reaches the shelf only when the board can say what it shows, and nothing it can say about it is sensitive.
The supervisor screens it before it is listed, so a refused picture is never named to the browser.

It never sends:

- a picture he pasted into a goblin's prompt, since it can be any screen of his;
- a picture whose call names no file or page, such as a browser or desktop screenshot tool called with no address, since nothing says what it shows;
- a picture a command returned, since a command can capture any screen, so a file is listed only from a tool that reads picture files (Read, `view_image`) and a page only from a connector's tool;
- a picture from a computer-use or desktop tool, since a desktop can show a terminal or a key;
- a picture whose file or address names a sign-in, sign-up or account page, a password, secret, token, key, credential or cookie, a settings or billing page, a vault or one-time code, or a terminal, console or shell.

The words are matched against the words of the tool, the file's path or the page's address, split at punctuation, between letters and digits and at case changes, and a word that starts with a stem such as login, auth, token or setting counts as that stem, so `sign-in.png`, `ApiKeys.png`, `HTTPSettings.png`, `token1.png` and `terminal_after.png` stay out while `design.png` does not.

## Tests

- Go: the screening keeps a page or concept picture and refuses each class above by name; the route answers only to the board's token and lists one group per goblin, newest first.
- Browser: a goblin's picture reaches the CEO pane under its group with its name, title, phase and line; two goblins make two groups and a third picture of one goblin stays in its group; the CEO's conversation, the Command Center and the CEO's terminal are unchanged by it; the shelf fits at 375, 768 and 1440 pixels in the board's one theme, which is dark (the board has no light theme to test).

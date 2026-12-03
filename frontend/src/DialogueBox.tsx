import type { ReactNode } from "react";
import { Avatar } from "./Avatar";
import type { Persona } from "./workflow";

// A goblin, or the CEO, coming up to the Overlord with something to say, drawn
// as a game dialogue box: the speaker's portrait, the speaker's name on a tab
// in lantern, what it says, and what he can do about it. A box whose words
// already name the speaker, such as an alert, has no tab.
export function DialogueBox({ persona, speaker, label, actions, children }: {
  persona: Persona; speaker?: string; label: string;
  actions: ReactNode; children: ReactNode;
}) {
  return <div className="dialogue" role="group" aria-label={label}>
    {speaker && <span className="dialogue-tab" aria-hidden="true">{speaker}</span>}
    <div className="dialogue-box">
      <span className="dialogue-portrait"><Avatar persona={persona} /></span>
      <div className="dialogue-text">{children}</div>
      <div className="dialogue-actions">{actions}</div>
    </div>
  </div>;
}

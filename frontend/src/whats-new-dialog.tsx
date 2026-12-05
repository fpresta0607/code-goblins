import { useEffect, useId, useRef, useState } from "react";
import { Avatar } from "./Avatar";
import { Icon } from "./Icon";
import type { ReleaseOffer } from "./types";
import { RELEASE_PAGE, type WhatsNewFeature, type WhatsNewRelease } from "./whats-new";
import "./whats-new.css";

// Every picture under src/whats-new, by its name there, such as
// "v0.5.23/home.webp", as the address the build gave it.
const PICTURES = Object.fromEntries(Object.entries(import.meta.glob<string>("./whats-new/**/*.webp", { eager: true, query: "?url", import: "default" }))
  .map(([path, address]) => [path.slice("./whats-new/".length), address]));

// One card of the window: a feature of a release, or the release the update
// card offers, which this board does not run yet and knows only by its notes.
type Card = { version: string; date: string; page: string } & ({ feature: WhatsNewFeature } | { offer: ReleaseOffer });

// The What's New window: the release goblin shows what each release brought,
// one feature to a card, with the feature's big icon, a picture of it, one
// sentence and an example of what you type or click and what happens. With
// several releases they come newest first, each named on a chip that jumps
// to it. It is a modal dialog, so the board behind takes no keyboard while it
// shows: the arrow keys move between cards, and X, Escape or Done close it
// and hand the keyboard back to what opened it.
export function WhatsNewDialog({ releases, offer, onClose }: { releases: WhatsNewRelease[]; offer?: ReleaseOffer; onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const next = useRef<HTMLButtonElement>(null);
  const title = useId();
  const [at, setAt] = useState(0);
  const [isBack, setIsBack] = useState(false);
  const cards: Card[] = [
    ...(offer ? [{ version: offer.to, date: offer.published.slice(0, 10), page: offer.page, offer }] : []),
    ...releases.flatMap((release) => release.features.map((feature) => ({ version: release.version, date: release.date, page: RELEASE_PAGE + release.version, feature }))),
  ];
  const versions = [...new Set(cards.map((card) => card.version))];
  const card = cards[at];
  const isLast = at === cards.length - 1;
  const named = `${at + 1} of ${cards.length}: ${"feature" in card ? card.feature.title : card.version + " is ready to install"}`;
  useEffect(() => {
    const element = dialog.current;
    const source = document.activeElement;
    element?.showModal();
    next.current?.focus();
    return () => { element?.close(); if (source instanceof HTMLElement && source.isConnected) source.focus(); };
  }, []);
  const go = (to: number) => {
    if (to < 0 || to >= cards.length || to === at) return;
    setIsBack(to < at);
    setAt(to);
    if (to === 0) next.current?.focus();
  };
  return <dialog ref={dialog} className="whats-new" aria-labelledby={title}
    onKeyDown={(event) => {
      if (event.key === "Escape") event.stopPropagation();
      if (event.key === "Tab") {
        const controls = Array.from(event.currentTarget.querySelectorAll<HTMLElement>('button:not(:disabled), a[href]'));
        const first = controls[0];
        const last = controls[controls.length - 1];
        if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus(); }
        else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
      }
      if (event.key === "ArrowRight") { event.preventDefault(); go(at + 1); }
      if (event.key === "ArrowLeft") { event.preventDefault(); go(at - 1); }
    }}
    onCancel={(event) => { event.preventDefault(); event.stopPropagation(); onClose(); }}>
    <div className="dialogue whats-new-frame">
      <h2 id={title} className="dialogue-tab">What's new in {card.version}</h2>
      <div className="dialogue-box whats-new-box">
        <header className="whats-new-head">
          <span className="dialogue-portrait"><Avatar persona="releases" /></span>
          <p className="whats-new-when">
            <time dateTime={card.date}>{new Date(card.date + "T00:00:00Z").toLocaleDateString(undefined, { day: "numeric", month: "long", year: "numeric", timeZone: "UTC" })}</time>
            {versions.length > 1 && <span>{versions.length} releases since you last looked</span>}
          </p>
          <button className="icon-button pixel-icon whats-new-close" aria-label="Close What's new" onClick={onClose}><Icon name="close" /></button>
        </header>
        {versions.length > 1 && <div className="whats-new-releases" role="group" aria-label="Releases">
          {versions.map((version) => <button key={version} className="chip" aria-pressed={version === card.version} onClick={() => go(cards.findIndex((each) => each.version === version))}>{version}</button>)}
        </div>}
        <section key={at} className={"whats-new-card" + (isBack ? " back" : "")} role="group" aria-roledescription="feature" aria-label={named}>
          {"feature" in card ? <>
            <figure className="whats-new-picture">
              <img src={PICTURES[card.feature.picture]} alt={card.feature.alt} width={960} height={540} />
              <span className="whats-new-icon" aria-hidden="true"><Icon name={card.feature.icon} /></span>
            </figure>
            <h3>{card.feature.title}</h3>
            <p>{card.feature.sentence}</p>
            <p className="whats-new-example"><span className="whats-new-action">{card.feature.example.action}</span><Icon name="next" /><span className="sr-only">, then </span><span>{card.feature.example.result}</span></p>
          </> : <>
            <div className="whats-new-picture whats-new-offer"><span className="whats-new-icon" aria-hidden="true"><Icon name="download" /></span></div>
            <h3>{card.version} is ready to install</h3>
            {card.offer.notes.length > 0 && <ul>{card.offer.notes.map((note) => <li key={note}>{note}</li>)}</ul>}
            <p className="whats-new-example"><span className="whats-new-action">Press Update on its card</span><Icon name="next" /><span className="sr-only">, then </span><span>The board restarts on {card.version}</span></p>
          </>}
        </section>
        <p className="sr-only" aria-live="polite">{named}</p>
        <footer className="whats-new-foot">
          <span className="whats-new-steps" role="img" aria-label={`Card ${at + 1} of ${cards.length}`}>{cards.map((_, index) => <span key={index} className={index === at ? "now" : ""} />)}</span>
          <a className="whats-new-page" href={card.page} target="_blank" rel="noreferrer">{card.version} on GitHub<Icon name="external" /></a>
          <span className="whats-new-moves">
            <button className="pixel-button outline" disabled={at === 0} onClick={() => go(at - 1)}>Back</button>
            <button ref={next} className="pixel-button" onClick={() => { if (isLast) onClose(); else go(at + 1); }}>{isLast ? "Done" : "Next"}</button>
          </span>
        </footer>
      </div>
    </div>
  </dialog>;
}

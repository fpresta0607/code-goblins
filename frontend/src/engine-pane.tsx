import { useCallback, useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type RefObject } from "react";
import { useEngineCatalog, type EngineModel } from "./engine-catalog";
import { effortsInOrder, effortTone, modelLabel, modelsInOrder, type EngineSetting } from "./engine-choices";
import { HarnessMark } from "./harness-mark";
import { Icon } from "./Icon";
import { shortModel } from "./model-name";
import { linkedText } from "./messageText";
import { LoadingLine } from "./loading-line";
import "./engine-pane.css";

// The most models the list shows at once before it scrolls, but for a
// harness whose model has more efforts than that.
const SHOWN_ROWS = 5;

// EnginePane is Modern Chat's one pane for a session's model and effort,
// opened from the model button in the box (the Overlord, 2026-10-28: "have
// the selected model at the very top and checked. That way you can keep it
// all in one little screen and one little modal"). It lists what the
// session's harness really offers, from the catalog the board read ahead
// (useEngineCatalog), so it opens at once: the model the session runs at the
// top, checked, then the newest of each family and then their older versions
// (#3179), and beside the list, on the pane's own surface, the efforts of the
// model he points at, focuses or taps, each in its level's colour (2026-10-28:
// "a horizontal model stems off the side of the hovered or clicked model";
// 2026-11-24: "make model selector ui more conencted rather than two seperate
// paenls"). The efforts start at the pane's top in a column as tall as the
// list, which scrolls inside that height with its edge faded where it goes
// on, so the two read as one control. What is chosen is checked, and what he
// points at or the keyboard is on is lit. A pick goes to onPick with the
// model and the effort it sets; a press outside the pane and its control
// closes it (onClose); Escape is the box's. The pane takes the keyboard as it
// opens, on the model it runs, or with setting effort on that model's
// efforts; the arrows move through the choices, and right and left into a
// model's efforts and back. A mouse's press on a model, or one on a model
// whose efforts are out, is its pick, so a tap, which cannot point, first
// brings out its efforts; only a mouse on a screen that can point brings
// them out by passing over a model, never the pointer a phone's browser moves
// under a tap as the page changes. The press reads the pointer, not the
// efforts, as a mouse's pass and press come too close together for them to
// be drawn.
export function EnginePane({ setting, harness, model, effort, control, onPick, onClose }: {
  setting: EngineSetting; harness: string; model: string; effort: string;
  control: RefObject<HTMLButtonElement | null>;
  onPick: (pick: { model?: EngineModel; effort?: string }) => void; onClose: () => void;
}) {
  const panes = useRef<HTMLDivElement>(null);
  const pane = useRef<HTMLDivElement>(null);
  const flyoutPane = useRef<HTMLDivElement>(null);
  const { data: catalog, error: catalogError, reload } = useEngineCatalog(true);
  // A catalog the board could not read is read again once as the pane
  // opens, which offers Retry while it still cannot.
  const hasRetried = useRef(false);
  useEffect(() => {
    if (catalogError && !hasRetried.current) reload();
    hasRetried.current = true;
  }, [catalogError, reload]);
  const offered = catalog?.find((item) => item.id === harness);
  const models = offered?.models ?? [];
  const running = models.find((listed) => listed.id === model) ?? models.find((listed) => !!model && shortModel(listed.id) === shortModel(model));
  const listed = modelsInOrder(models, running);
  // The model whose efforts are out, and the one whose efforts were out when
  // a press on it began.
  const [flyout, setFlyout] = useState<string | null>(null);
  const pressed = useRef("");
  const shown = listed.find((each) => each.id === flyout);
  const shouldFocusEffort = useRef(false);
  const isListed = listed.length > 0, hasEfforts = !!listed[0]?.efforts.length;
  // The efforts' column and its title stand while any model has efforts, with
  // a row for each of the most efforts any model has, so the pane keeps its
  // size as he moves from model to model, even onto one that has none, and
  // the list beside it shows its models in that height.
  const hasEffortColumn = listed.some((each) => each.efforts.length > 0);
  const effortRows = Math.max(Math.min(listed.length, SHOWN_ROWS), ...listed.map((each) => each.efforts.length));
  // Whether the list goes on past its top or its foot, which fades that edge,
  // read again as it scrolls, as its models change and as the pane's height
  // does, as when a phone turns.
  const [edges, setEdges] = useState({ hasMoreAbove: false, hasMoreBelow: false });
  const measure = useCallback(() => {
    const list = pane.current;
    if (!list) return;
    const hasMoreAbove = list.scrollTop > 1, hasMoreBelow = list.scrollTop + list.clientHeight < list.scrollHeight - 1;
    setEdges((prior) => prior.hasMoreAbove === hasMoreAbove && prior.hasMoreBelow === hasMoreBelow ? prior : { hasMoreAbove, hasMoreBelow });
  }, []);
  useLayoutEffect(measure);
  useEffect(() => {
    if (!pane.current) return;
    const resize = new ResizeObserver(measure);
    resize.observe(pane.current);
    return () => resize.disconnect();
  }, [measure]);
  useEffect(() => {
    shouldFocusEffort.current = setting === "effort" && hasEfforts;
    (pane.current?.querySelector<HTMLElement>("[role=menuitemradio]") ?? pane.current)?.focus({ preventScroll: true });
  }, [isListed, hasEfforts, setting]);
  useLayoutEffect(() => {
    if (!shouldFocusEffort.current || !flyoutPane.current) return;
    shouldFocusEffort.current = false;
    const efforts = Array.from(flyoutPane.current.querySelectorAll<HTMLElement>("[role=menuitemradio]"));
    (efforts.find((item) => item.getAttribute("aria-checked") === "true") ?? efforts[0])?.focus();
  });
  useEffect(() => {
    const away = (event: PointerEvent) => {
      const target = event.target as Node;
      if (!panes.current?.contains(target) && !control.current?.contains(target)) onClose();
    };
    document.addEventListener("pointerdown", away);
    return () => document.removeEventListener("pointerdown", away);
  }, [control, onClose]);
  const keys = (event: KeyboardEvent<HTMLDivElement>) => {
    const within = flyoutPane.current?.contains(document.activeElement) ? flyoutPane.current : pane.current;
    const items = Array.from(within?.querySelectorAll<HTMLElement>("[role=menuitemradio]") ?? []);
    const at = items.indexOf(document.activeElement as HTMLElement);
    if (event.key === "ArrowRight" && within === pane.current && flyout && items[at]?.dataset.model === flyout) {
      const efforts = Array.from(flyoutPane.current?.querySelectorAll<HTMLElement>("[role=menuitemradio]") ?? []);
      (efforts.find((item) => item.getAttribute("aria-checked") === "true") ?? efforts[0])?.focus();
    } else if (event.key === "ArrowLeft" && within === flyoutPane.current && flyout) {
      pane.current?.querySelector<HTMLElement>(`[data-model="${CSS.escape(flyout)}"]`)?.focus();
    } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      items[(at + (event.key === "ArrowDown" ? 1 : -1) + items.length) % items.length]?.focus();
    } else return;
    event.preventDefault();
  };
  const choice = (key: string, label: string, isChosen: boolean, tone: string, pick: () => void) => <button key={key} type="button" role="menuitemradio" aria-checked={isChosen} className="engine-choice" onClick={pick}>
    <span className={"engine-choice-label" + (tone ? " effort-level " + tone : "")}>{label}</span>
    {isChosen && <Icon name="check" />}
  </button>;
  return <div ref={panes} className={"popup-surface engine-panes" + (hasEffortColumn ? " has-efforts" : "")} onKeyDown={keys}>
    <div ref={pane} className={"engine-pane" + (edges.hasMoreAbove ? " more-above" : "") + (edges.hasMoreBelow ? " more-below" : "")} role="menu" aria-label="Model" tabIndex={-1} onScroll={measure}>
      <p className="engine-pane-title"><HarnessMark harness={harness} />Model</p>
      {catalogError ? <button type="button" className="labelled-button engine-pane-retry" onClick={reload}><Icon name="refresh" />Retry</button>
        : !catalog ? <LoadingLine text="Reading the session's models" />
        : offered?.reason ? <p className="engine-pane-note" role="status">{linkedText(offered.reason)}</p>
        : !listed.length ? <p className="engine-pane-note" role="status">This harness lists no models.</p>
        : listed.map((each) => {
          const hasEfforts = each.efforts.length > 0;
          return <button key={each.id} data-model={each.id} type="button" role="menuitemradio" aria-checked={each === running}
            aria-haspopup={hasEfforts ? "menu" : undefined} aria-expanded={hasEfforts ? flyout === each.id : undefined} className="engine-choice"
            onPointerEnter={(event) => { if (event.pointerType === "mouse" && matchMedia("(hover: hover)").matches) setFlyout(hasEfforts ? each.id : null); }}
            onPointerDown={(event) => { pressed.current = event.pointerType === "mouse" || flyout === each.id ? each.id : ""; }}
            onFocus={() => setFlyout(hasEfforts ? each.id : null)}
            onClick={(event) => {
              if (hasEfforts && (event.detail ? pressed.current !== each.id : flyout !== each.id)) setFlyout(each.id);
              else onPick({ model: each });
            }}>
            <span className="engine-choice-label">{modelLabel(each.name)}</span>
            {each === running && <Icon name="check" />}
          </button>;
        })}
    </div>
    {hasEffortColumn && <div ref={flyoutPane} className="engine-flyout" role={shown ? "menu" : undefined} aria-label={shown ? "Effort" : undefined}
      style={{ gridTemplateRows: `auto repeat(${effortRows}, var(--choice-height))` }}>
      <p className="engine-pane-title">Effort</p>
      {shown && effortsInOrder(shown.efforts).map((level) => choice(level, level, shown === running && level === effort, effortTone(level),
        () => onPick(shown === running ? { effort: level } : { model: shown, effort: level })))}
    </div>}
  </div>;
}

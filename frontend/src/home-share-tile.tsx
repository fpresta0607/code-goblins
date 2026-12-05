import { useEffect, useRef, useState, type ReactNode } from "react";
import { useClickFeedback } from "./click-feedback";
import { Icon } from "./Icon";
import { shareTile, type HomeTile } from "./home-panel-row";

// A window, tab or screen of this PC that the browser's share picker gave
// Home (#3208): its stream and the name its tile wears.
export interface SharedWindow { stream: MediaStream; name: string }

// Whether this browser can share one: a phone's cannot, nor a page opened
// over plain http from another machine.
export const HAS_SHARE_PICKER = typeof navigator.mediaDevices?.getDisplayMedia === "function";

// useSharedWindows holds the windows shared to Home's tiles, by their tile.
// share asks the browser's own picker for one and gives the tile it shows
// in, or nothing when the picker shared none, which failure then says in the
// browser's words: his own Cancel and a share his system or a policy denied
// throw the same error. keepOnly stops sharing each window whose tile is not
// among tiles, and a window he stops sharing from the browser leaves by
// itself.
export function useSharedWindows() {
  const [shares, setShares] = useState<ReadonlyMap<HomeTile, SharedWindow>>(() => new Map());
  const [failure, showFailure] = useClickFeedback();
  const share = async (): Promise<HomeTile | null> => {
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getDisplayMedia({ video: true });
    } catch (error) {
      showFailure("Nothing was shared: " + (error instanceof Error ? error.message : String(error)));
      return null;
    }
    const tile = shareTile(stream.id);
    const [track] = stream.getVideoTracks();
    const surface = track.getSettings().displaySurface;
    const kind = surface === "monitor" ? "Your screen" : surface === "browser" ? "Your tab" : surface === "window" ? "Your window" : "Your share";
    const names = [...shares.values()].map((each) => each.name);
    let name = kind;
    for (let number = 2; names.includes(name); number++) name = `${kind} ${number}`;
    track.addEventListener("ended", () => setShares((now) => new Map([...now].filter(([each]) => each !== tile))), { once: true });
    setShares((now) => new Map(now).set(tile, { stream, name }));
    return tile;
  };
  const keepOnly = (tiles: HomeTile[]) => {
    const gone = [...shares].filter(([tile]) => !tiles.includes(tile));
    if (gone.length === 0) return;
    for (const [, { stream }] of gone) for (const track of stream.getTracks()) track.stop();
    setShares((now) => new Map([...now].filter(([tile]) => tiles.includes(tile))));
  };
  return { shares, failure, share, keepOnly };
}

// HomeShareTile is a window, tab or screen of this PC shared to Home through
// the browser's own share picker (#3208), live and view only, since he
// clicks and types in the real one: the picture under a bar with its name,
// a dot and Sharing, and the tile's tools, Full screen as a goblin's browser
// has it, and Stop sharing. On a phone's width it covers the chat, with a
// back arrow to the chat in their place, which stops sharing too.
export function HomeShareTile({ share, isFull, onFull, onClose, back }: { share: SharedWindow; isFull: boolean; onFull: () => void; onClose: () => void; back?: ReactNode }) {
  const video = useRef<HTMLVideoElement>(null);
  useEffect(() => {
    if (video.current) video.current.srcObject = share.stream;
  }, [share.stream]);
  return <section className="screen-view tile" aria-label={share.name}>
    <div className="screen-bar">
      {back}
      <p className="screen-owner"><strong>{share.name}</strong></p>
      <p className="share-state"><span className="screen-dot live" aria-hidden="true" />Sharing</p>
      {!back && <>
        <button type="button" className="tile-tool" aria-label="Full screen" aria-pressed={isFull} data-tip="Full screen" onClick={onFull}><Icon name={isFull ? "restore" : "maximize"} /></button>
        <button type="button" className="tile-tool" aria-label={"Stop sharing " + share.name.toLowerCase()} data-tip="Stop sharing" onClick={onClose}><Icon name="close" /></button>
      </>}
    </div>
    <div className="screen-stage"><video ref={video} className="share-video" autoPlay muted playsInline /></div>
  </section>;
}

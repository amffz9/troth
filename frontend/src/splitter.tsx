// The border between the explorer and the open tab. Drag it, or focus it and
// use the arrow keys (Shift for bigger steps, Home and End for the limits).
import { changed, state, type State } from "./store";

const STORAGE_KEY = "troth.explorerWidth";
const MIN_WIDTH = 240;
const STEP = 16;
const BIG_STEP = 64;

/** Explorer width at start: wide enough for a label, a state word and host:port in full. */
export const DEFAULT_EXPLORER_WIDTH = 520;

export function savedExplorerWidth(): number {
  let saved = 0;
  try {
    saved = Number(localStorage.getItem(STORAGE_KEY));
  } catch {
    // No storage: the window starts with the default width.
  }
  return Number.isFinite(saved) && saved >= MIN_WIDTH ? saved : DEFAULT_EXPLORER_WIDTH;
}

/** What the other parts of the window need; the details widths match mainColumns in app.tsx. */
const TAB_WIDTH = 360;
const SPLITTER_WIDTH = 5;
const detailsWidth = () => Math.max(300, 0.26 * window.innerWidth);

/** The widest the explorer may be, so the open tab keeps its place beside it. */
function maxWidth(detailsOpen: boolean): number {
  return Math.max(
    MIN_WIDTH,
    Math.floor(window.innerWidth - SPLITTER_WIDTH - TAB_WIDTH - (detailsOpen ? detailsWidth() : 0)),
  );
}

/**
 * The width to draw. The saved width is what the user chose; a smaller window
 * or an open details panel limits it for as long as that lasts.
 */
export function shownExplorerWidth(appState: State): number {
  return Math.min(maxWidth(appState.detailsOpen), appState.explorerWidth);
}

function setExplorerWidth(px: number) {
  state.explorerWidth = Math.round(Math.min(maxWidth(state.detailsOpen), Math.max(MIN_WIDTH, px)));
  changed();
}

function saveExplorerWidth() {
  try {
    localStorage.setItem(STORAGE_KEY, String(state.explorerWidth));
  } catch {
    // No storage, or a full one: the width lasts until the window closes.
  }
}

export function Splitter() {
  const width = shownExplorerWidth(state);
  const widest = maxWidth(state.detailsOpen);
  const onKeyDown = (e: KeyboardEvent) => {
    const step = e.shiftKey ? BIG_STEP : STEP;
    switch (e.key) {
      case "ArrowLeft":
        setExplorerWidth(width - step);
        break;
      case "ArrowRight":
        setExplorerWidth(width + step);
        break;
      case "Home":
        setExplorerWidth(MIN_WIDTH);
        break;
      case "End":
        setExplorerWidth(widest);
        break;
      default:
        return;
    }
    saveExplorerWidth();
    e.preventDefault();
  };
  const onPointerDown = (e: PointerEvent) => {
    const handle = e.currentTarget as HTMLElement;
    handle.setPointerCapture(e.pointerId);
    const startX = e.clientX;
    const startWidth = width;
    const onMove = (ev: PointerEvent) => setExplorerWidth(startWidth + ev.clientX - startX);
    // Every drag ends with the capture, also one the system cancels.
    const onEnd = () => {
      handle.removeEventListener("pointermove", onMove);
      saveExplorerWidth();
    };
    handle.addEventListener("pointermove", onMove);
    handle.addEventListener("lostpointercapture", onEnd, { once: true });
    e.preventDefault();
  };
  return (
    <div
      id="splitter"
      class="splitter"
      role="separator"
      aria-orientation="vertical"
      aria-label="Explorer width"
      aria-valuenow={width}
      aria-valuemin={MIN_WIDTH}
      aria-valuemax={widest}
      tabIndex={0}
      onKeyDown={onKeyDown}
      onPointerDown={onPointerDown}
    />
  );
}

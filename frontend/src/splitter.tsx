// The border between the explorer and the page. Drag it, or focus it and use
// the arrow keys (Shift for bigger steps, Home and End for the limits).
import {
  keepExplorerWidth,
  MIN_EXPLORER_WIDTH,
  setExplorerWidth,
  shownExplorerWidth,
  widestExplorer,
} from "./layout";

const STEP = 16;
const BIG_STEP = 64;

export function Splitter() {
  const width = shownExplorerWidth();
  const widest = widestExplorer();
  const onKeyDown = (event: KeyboardEvent) => {
    const step = event.shiftKey ? BIG_STEP : STEP;
    const widthFor: Record<string, number> = {
      ArrowLeft: width - step,
      ArrowRight: width + step,
      Home: MIN_EXPLORER_WIDTH,
      End: widest,
    };
    const wanted = widthFor[event.key];
    if (wanted === undefined || event.altKey) return;
    setExplorerWidth(wanted);
    keepExplorerWidth();
    event.preventDefault();
  };
  const onPointerDown = (event: PointerEvent) => {
    const handle = event.currentTarget as HTMLElement;
    handle.setPointerCapture(event.pointerId);
    const startX = event.clientX;
    const onMove = (move: PointerEvent) => setExplorerWidth(width + move.clientX - startX);
    // Every drag ends with the capture, also one the system cancels.
    const onEnd = () => {
      handle.removeEventListener("pointermove", onMove);
      keepExplorerWidth();
    };
    handle.addEventListener("pointermove", onMove);
    handle.addEventListener("lostpointercapture", onEnd, { once: true });
    event.preventDefault();
  };
  return (
    <div
      id="splitter"
      class="splitter"
      role="separator"
      aria-orientation="vertical"
      aria-label="Explorer width"
      aria-valuenow={width}
      aria-valuemin={MIN_EXPLORER_WIDTH}
      aria-valuemax={widest}
      tabIndex={0}
      onKeyDown={onKeyDown}
      onPointerDown={onPointerDown}
    />
  );
}

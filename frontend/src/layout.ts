// The sizes that the window computes with. Each is written once, here; the
// style sheets read them as custom properties (layoutProperties).
import { changed, state } from "./store";
import { load, save } from "./storage";

const metrics = {
  compact: { tree: 24, result: 22, header: 27 },
  roomy: { tree: 30, result: 26, header: 32 },
};
export const sizes = () => metrics[state.settings.density];

/** Height of an explorer row in pixels. */
export const rowHeight = () => sizes().tree;

/** The explorer's width in pixels: at start, and what the user can choose. */
const START_WIDTH = 300;
export const MIN_EXPLORER_WIDTH = 220;
const MAX_EXPLORER_WIDTH = 640;

/** What the page keeps beside the explorer. */
const PAGE_WIDTH = 360;
const DETAILS_WIDTH = 304;

/** Below this the details lie over the page instead of taking room from it. */
const ROOM_FOR_DETAILS = 1180;
export const detailsAreOverlay = () => window.innerWidth < ROOM_FOR_DETAILS;

/** Below this the explorer lies over the page too, and a button shows it. */
const ROOM_FOR_EXPLORER = 760;
export const explorerIsOverlay = () => window.innerWidth < ROOM_FOR_EXPLORER;

const detailsTakeRoom = () => state.detailsOpen && !detailsAreOverlay();

/** The widest the explorer may be, so that the page keeps its place beside it. */
export function widestExplorer(): number {
  const room = window.innerWidth - PAGE_WIDTH - (detailsTakeRoom() ? DETAILS_WIDTH : 0);
  return Math.max(MIN_EXPLORER_WIDTH, Math.min(MAX_EXPLORER_WIDTH, Math.floor(room)));
}

/**
 * The width to draw. state.explorerWidth is what the user chose; a smaller
 * window or the details limit it for as long as that lasts.
 */
export const shownExplorerWidth = () => Math.min(widestExplorer(), state.explorerWidth);

const STORED_AS = "explorerWidth";

export function restoreExplorerWidth() {
  const stored = load(STORED_AS);
  const usable = typeof stored === "number" && stored >= MIN_EXPLORER_WIDTH;
  state.explorerWidth = usable ? Math.min(MAX_EXPLORER_WIDTH, stored) : START_WIDTH;
}

export function setExplorerWidth(pixels: number) {
  state.explorerWidth = Math.round(Math.min(widestExplorer(), Math.max(MIN_EXPLORER_WIDTH, pixels)));
  changed();
}

export const keepExplorerWidth = () => save(STORED_AS, state.explorerWidth);

/** The sizes as custom properties, for the window's outermost element. */
export function layoutProperties(): Record<string, string> {
  return {
    "--result-height": sizes().result + "px",
    "--result-head": sizes().header + "px",
    "--row-height": `${rowHeight()}px`,
    "--explorer-width": `${shownExplorerWidth()}px`,
    "--details-width": `${DETAILS_WIDTH}px`,
  };
}

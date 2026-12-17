// Opening and closing the search of names and the list of actions. They float
// over the top of the window and do not block it: Escape or a click elsewhere
// closes them, and the focus returns to where it was.
import { menuInFocus } from "./contextmenu";
import { focusSoon } from "./focus";
import type { Menu } from "./menu";
import { changed, state } from "./store";

export interface OpenPalette {
  kind: "search" | "command";
  /** What stands in the field at first. */
  query: string;
  /** What could be done with the thing in focus when it was opened. */
  on: () => Menu | undefined;
}

let lastFocus: HTMLElement | null = null;

export function openPalette(kind: OpenPalette["kind"], query = "") {
  // Asked now: as soon as the palette has the focus, nobody could tell what was meant.
  const on = state.palette ? state.palette.on : menuInFocus();
  if (!state.palette) lastFocus = document.activeElement as HTMLElement | null;
  state.palette = { kind, query, on };
  changed();
}

export function closePalette() {
  state.palette = null;
  changed();
  const back = lastFocus;
  lastFocus = null;
  focusSoon(() => {
    if (state.palette) return null;
    const isThere = back && back !== document.body && document.contains(back);
    return isThere ? back : document.getElementById("tree");
  });
}

/** Closes it first, so that what is chosen can put the focus where it belongs. */
export function closePaletteAndRun(run: () => void) {
  closePalette();
  requestAnimationFrame(run);
}

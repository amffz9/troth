// Opening and closing the search of names, the list of actions and the choice of a database. They float
// over the top of the window and do not block it: Escape or a click elsewhere
// closes them, and the focus returns to where it was.
import { menuInFocus } from "./contextmenu";
import { focusSoon } from "./focus";
import type { Menu } from "./menu";
import { changed, state } from "./store";
import type { DbObject } from "./types";

/** What a chosen database is for. */
export interface PlacePurpose {
  purpose: string;
  then: (place: { profile: string; db: string }) => void;
}

export interface OpenPalette {
  kind: "search" | "command" | "place";
  /** What stands in the field at first. */
  query: string;
  /** What could be done with the thing in focus when it was opened. */
  on: () => Menu | undefined;
  /** For "search" only: finds this object in other databases, until something else is typed. */
  elsewhere?: { profile: string; object: DbObject };
  /** For "place" only. */
  wanted?: PlacePurpose;
}

let lastFocus: HTMLElement | null = null;

export function openPalette(kind: OpenPalette["kind"], query = "", wanted?: PlacePurpose) {
  // Asked now: as soon as the palette has the focus, nobody could tell what was meant.
  const on = state.palette ? state.palette.on : menuInFocus();
  if (!state.palette) lastFocus = document.activeElement as HTMLElement | null;
  state.palette = { kind, query, on, wanted };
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

/** Looks for a table or another object of the same name and kind in every other database. */
export function findElsewhere(profile: string, object: DbObject) {
  openPalette("search", [object.schema, object.name].filter(Boolean).join("."));
  state.palette!.elsewhere = { profile, object };
}

/** Closes it first, so that what is chosen can put the focus where it belongs. */
export function closePaletteAndRun(run: () => void) {
  closePalette();
  requestAnimationFrame(run);
}

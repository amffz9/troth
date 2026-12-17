// Menus: what can be done with the thing under the pointer, or with the
// selected one. A menu begins with a heading that names the thing and its place
// in full, so it can never act on a namesake somewhere else. An entry that
// cannot run now stays in the list and says why.
import { changed, state } from "./store";
import type { Environment } from "./types";

export interface MenuItem {
  label: string;
  run?: () => void;
  /** The shortcut that does the same. */
  keys?: string;
  /** Why it cannot be done now. */
  off?: string;
  /** Small text at the end, such as a count. */
  note?: string;
  /** One of several choices, or a switch; "on" says whether it is chosen. */
  choice?: "radio" | "checkbox";
  on?: boolean;
  items?: MenuItem[];
}

export interface MenuHead {
  title: string;
  place?: string;
  environment?: Environment;
}

export interface OpenMenu {
  head?: MenuHead;
  groups: MenuItem[][];
  /** The corner of the pointer, or of the button that opened it. */
  x: number;
  y: number;
  /** Where the focus goes back to. */
  from: HTMLElement | null;
}

export function openMenuAt(x: number, y: number, groups: MenuItem[][], head?: MenuHead) {
  const from = state.menu ? state.menu.from : (document.activeElement as HTMLElement | null);
  state.menu = { head, groups: groups.filter((group) => group.length > 0), x, y, from };
  changed();
}

/** Opens a menu under an element, for example the button that stands for it. */
export function openMenuUnder(element: Element, groups: MenuItem[][], head?: MenuHead) {
  const box = element.getBoundingClientRect();
  openMenuAt(box.left, box.bottom, groups, head);
}

export function closeMenu() {
  const from = state.menu?.from;
  state.menu = null;
  changed();
  if (from && document.contains(from)) from.focus();
}

export function runItem(item: MenuItem) {
  if (item.off !== undefined || !item.run) return;
  closeMenu(); // first, so that the focus can go where the action puts it
  item.run();
}

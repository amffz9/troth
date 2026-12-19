// Menus: what can be done with the thing under the pointer, or with the
// selected one. A menu begins with a heading that names the thing and its place
// in full, so it can never act on a namesake somewhere else. An entry that
// cannot run now stays in the list and says why.
import { say } from "./messages";
import type { IconName } from "./icons";
import { changed, state } from "./store";

export interface MenuItem {
  label: string;
  icon?: IconName;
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
  /** Set for a connection or a database. */
  readOnly?: boolean;
  tag?: string;
}

/** What can be done with one thing: the heading that names it, and the entries in groups. */
export interface Menu {
  head?: MenuHead;
  groups: MenuItem[][];
}

export interface OpenMenu extends Menu {
  /** The corner of the pointer, or of the button that opened it. */
  x: number;
  y: number;
  /** Where the focus goes back to. */
  from: HTMLElement | null;
  trigger?: Element;
}

function openMenuAt(x: number, y: number, { head, groups }: Menu, trigger?: Element) {
  const from = state.menu ? state.menu.from : (document.activeElement as HTMLElement | null);
  state.menu = { head, groups: groups.filter((group) => group.length > 0), x, y, from, trigger };
  changed();
}

/** Opens a menu under an element, for example the button that stands for it. */
export function openMenuUnder(element: Element, menu: Menu) {
  const box = element.getBoundingClientRect();
  if (state.menu?.trigger === element) return closeMenu();
  openMenuAt(box.left, box.bottom, menu, element);
}

const RIGHT_BUTTON = 2;

/**
 * Opens a menu where the user asked for it: at the pointer, or under the thing
 * that has the focus when a key asked (the menu key, or Shift+F10).
 */
export function openMenuFor(event: MouseEvent, menu: Menu, element = event.currentTarget as Element) {
  event.preventDefault();
  event.stopPropagation();
  if (event.button === RIGHT_BUTTON) openMenuAt(event.clientX, event.clientY, menu);
  else openMenuUnder(element, menu);
}

/**
 * Runs the entry that has this shortcut, also one in a submenu, if it is one of
 * those wanted here. So a shortcut does what the menu says, and no more.
 * Returns whether there is one.
 */
export function runShortcut(menu: Menu, keys: string, wanted: string[]): boolean {
  if (!wanted.includes(keys)) return false;
  const entries = menu.groups.flat().flatMap((item) => [item, ...(item.items ?? [])]);
  const entry = entries.find((item) => item.keys === keys);
  if (!entry) return false;
  if (entry.off !== undefined) say(entry.off);
  else entry.run?.();
  return true;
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

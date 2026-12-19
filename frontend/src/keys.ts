// Window-wide keyboard shortcuts. Everything works by keyboard (design §7);
// the command palette lists every action by name. Shortcuts of one thing, such
// as copying its name, are in its menu and run on the row that has the focus.
import { newConnection } from "./connectionActions";
import { closeNewestMessage } from "./messages";
import { showInExplorer } from "./navigation";
import { closeTab, goToNextTab } from "./opentabs";
import { closePalette, openPalette } from "./palette";
import { goStep, reopenClosed, walkTabs } from "./reopen";
import { activeTab, changed, currentTarget, state } from "./store";
import { endWalk } from "./trail";
import {
  find,
  focusPage,
  focusTree,
  goToNextRegion,
  openSettings,
  refreshCurrent,
  toggleDetails,
  toggleExplorer,
} from "./windowactions";

/**
 * A pressed key as it is written in menus, such as "Ctrl+Shift+T". Ctrl stands
 * for the platform's own key, which is Cmd on a Mac.
 */
export function nameOfKey(event: KeyboardEvent): string {
  const isMac = state.info?.platform.modifier === "Cmd";
  const held = [
    (isMac ? event.metaKey : event.ctrlKey) && "Ctrl",
    event.altKey && "Alt",
    event.shiftKey && "Shift",
  ].filter(Boolean);
  const usePhysicalKey =
    (event.ctrlKey || event.metaKey) &&
    !event.altKey &&
    /^[^\x00-\x7F]$/.test(event.key) &&
    /^Key[A-Z]$/.test(event.code);
  const key = usePhysicalKey
    ? event.code.slice(3)
    : event.key.length === 1
      ? event.key.toUpperCase()
      : event.key.replace("Arrow", "");
  return [...held, key].join("+");
}

const shortcuts: Record<string, () => void> = {
  F1: () => openPalette("command"),
  "Ctrl+Shift+P": () => openPalette("command"),
  "Ctrl+K": () => openPalette("search"),
  "Ctrl+N": newConnection,
  "Ctrl+W": () => closeTab(activeTab()),
  "Ctrl+Shift+T": reopenClosed,
  "Ctrl+PageDown": () => goToNextTab(1),
  "Ctrl+PageUp": () => goToNextTab(-1),
  "Alt+Left": () => goStep(-1),
  "Alt+Right": () => goStep(1),
  "Ctrl+1": () => goOutOfPalette(focusTree),
  "Ctrl+2": () => goOutOfPalette(focusPage),
  F6: () => goToNextRegion(1),
  "Shift+F6": () => goToNextRegion(-1),
  "Ctrl+F": find,
  "Ctrl+I": toggleDetails,
  "Ctrl+,": openSettings,
  F5: refreshCurrent,
  "Ctrl+R": refreshCurrent,
  "Alt+F1": () => {
    const target = currentTarget();
    if (target) showInExplorer(target);
  },
};

/** What these do in a browser is of no use here: print, save, history and so on. */
const unused = new Set(["P", "S", "O", "J", "H", "L"].map((key) => `Ctrl+${key}`));

export function handleKey(event: KeyboardEvent) {
  const isHandled = () => {
    event.preventDefault();
    event.stopPropagation();
  };
  // Ctrl+Tab is the same on every platform, and goes on for as long as Ctrl is held.
  if (event.ctrlKey && event.key === "Tab") {
    walkTabs(event.shiftKey ? -1 : 1);
    return isHandled();
  }
  if (event.key === "Escape") {
    if (state.question && !state.question.stillOpen()) state.question = null;
    if (state.menu || state.question) return; // they close themselves
    if (state.palette) closePalette();
    else if (
      event.target instanceof Element &&
      event.target.closest("input:not(#filter),textarea,.cm-editor")
    )
      return;
    else if (state.filter && event.target instanceof Element && event.target.id === "filter") return;
    else if (state.explorerOpen) toggleExplorer();
    else if (!closeNewestMessage()) return;
    return isHandled();
  }
  const key = nameOfKey(event);
  if (key === "Ctrl+F" && event.target instanceof Element && event.target.closest("#result-grid")) return;
  if (event.repeat && (key === "F5" || key === "Ctrl+R")) return isHandled();
  if (key in shortcuts) shortcuts[key]();
  else if (!unused.has(key)) return;
  isHandled();
}

/** Ctrl+Tab goes on for as long as Ctrl is held. Nobody hears of the key while another window has the focus. */
export function handleKeyUp(event: KeyboardEvent) {
  if (event.key === "Control") endWalk();
}

const BACK_BUTTON = 3;
const FORWARD_BUTTON = 4;

/** The two buttons at the side of a mouse. */
export function handleMouseUp(event: MouseEvent) {
  if (event.button !== BACK_BUTTON && event.button !== FORWARD_BUTTON) return;
  goStep(event.button === BACK_BUTTON ? -1 : 1);
  event.preventDefault();
}

function goOutOfPalette(go: () => void) {
  if (state.palette) {
    state.palette = null;
    changed();
  }
  go();
}

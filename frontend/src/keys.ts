// Window-wide keyboard shortcuts. Everything works by keyboard (design §7);
// the command palette lists every action by name.
import { closePalette, openPalette } from "./palettes";
import { closeTab, goToNextTab } from "./opentabs";
import { goStep, reopenClosed, walkTabs } from "./reopen";
import { activeTab, changed, state } from "./store";
import { endWalk } from "./trail";
import { closeNewestMessage } from "./messages";
import { newConnection } from "./connectionActions";
import { find, focusPanel, focusTree, refreshCurrent, toggleDetails } from "./commands";

export function handleKey(event: KeyboardEvent) {
  const cmd = state.info?.platform.modifier === "Cmd";
  const mod = cmd ? event.metaKey : event.ctrlKey;
  const pressedKey = event.key.toLowerCase();
  const done = () => {
    event.preventDefault();
    event.stopPropagation();
  };
  if (event.key === "Escape") {
    if (state.palette) {
      closePalette();
      done();
      return;
    }
    if (closeNewestMessage()) done();
    return;
  }
  if (event.key === "F1" || (mod && event.shiftKey && pressedKey === "p")) {
    openPalette("command");
    done();
    return;
  }
  if (event.ctrlKey && event.key === "Tab") {
    walkTabs(event.shiftKey ? -1 : 1);
    done();
    return;
  }
  if (event.key === "F5") {
    refreshCurrent();
    done();
    return;
  }
  if (event.altKey && !mod && (event.key === "ArrowLeft" || event.key === "ArrowRight")) {
    goStep(event.key === "ArrowLeft" ? -1 : 1);
    done();
    return;
  }
  if (mod && event.shiftKey && pressedKey === "t") {
    reopenClosed();
    done();
    return;
  }
  if (!mod || event.altKey) return;
  switch (pressedKey) {
    case "k":
      openPalette("search");
      break;
    case "i":
      toggleDetails();
      break;
    case "w":
      closeTab(activeTab());
      break;
    case "n":
      newConnection();
      break;
    case "r":
      refreshCurrent();
      break;
    case "f":
      find();
      break;
    case "1":
      closePaletteIfOpen();
      focusTree();
      break;
    case "2":
      closePaletteIfOpen();
      focusPanel();
      break;
    case "pagedown":
      goToNextTab(1);
      break;
    case "pageup":
      goToNextTab(-1);
      break;
    case "p":
    case "s":
    case "o":
    case "g":
    case "u":
    case "j":
    case "h":
    case "l":
    case "=":
    case "-":
    case "0":
      break; // browser shortcuts that do nothing useful here
    default:
      return;
  }
  done();
}

/** Ctrl+Tab goes on for as long as Ctrl is held. */
export function handleKeyUp(event: KeyboardEvent) {
  if (event.key === "Control") endWalk();
}

function closePaletteIfOpen() {
  if (state.palette) {
    state.palette = null;
    changed();
  }
}

// Opening something again that was open before: by Back and Forward, or after
// it was closed. Its content is always fetched anew, never taken from then.
import { editConnection } from "./connectionActions";
import { reviewCertificate } from "./certificateActions";
import { openAttention, openOverview } from "./databaseActions";
import { openVerify } from "./lookupActions";
import { say } from "./messages";
import { openObject } from "./objectActions";
import { activate, openTab } from "./opentabs";
import { placeName } from "./places";
import { choosePlace } from "./queryActions";
import { reopenChange } from "./changeActions";
import { forgetClosed } from "./savedQueries";
import { conn, type QueryTab, state, type Tab } from "./store";
import { openSettings } from "./windowactions";
import { canReturnTo, takeStep, walkOn } from "./trail";

function openAgain(tab: Tab, options: { keep: boolean; at?: number }) {
  if (state.tabs.some((open) => open.id === tab.id)) return activate(tab.id);
  switch (tab.kind) {
    case "object":
      return void openObject(tab.profile, tab.key, tab.schema, tab.name, { ...options, view: tab.sub });
    case "verify":
      return void openVerify(tab.profile, tab.db);
    case "overview":
      return openOverview(tab.profile, tab.db);
    case "attention":
      return openAttention();
    case "settings":
      return openSettings();
    case "certificate":
      return reviewCertificate(tab.profile); // nothing opens if it was settled meanwhile
    case "query":
      return reopenQuery(tab, options.at);
    case "change":
      return reopenChange(tab, options.at);
    case "connection":
      if (tab.profile) return editConnection(tab.profile);
      return openTab(tab, options.at); // what was typed into a new connection is in the tab alone
  }
}

/**
 * Opens a closed query with its text. What it showed is gone. When its
 * connection was removed the text needs another place, and Troth does not guess one.
 */
export function reopenQuery(tab: QueryTab, at?: number) {
  const open = () => {
    forgetClosed(tab);
    openTab(tab, at);
  };
  if (conn(tab.profile)) return open();
  choosePlace(`Open ${tab.title} in`, (place) => {
    Object.assign(tab, place, { placeWords: placeName(place) });
    open();
  });
}

/** Back or Forward. An object that was closed meanwhile comes back as a preview. */
export function goStep(direction: 1 | -1) {
  const tab = takeStep(direction);
  if (tab) openAgain(tab, { keep: false });
  else say(direction < 0 ? "There is nothing before this." : "There is nothing after this.");
}

/** Opens what was closed last. */
export function reopenClosed() {
  state.closed = state.closed.filter(({ tab }) => canReturnTo(tab));
  const last = state.closed.pop();
  if (last) openAgain(last.tab, { keep: true, at: last.index });
  else say("Nothing was closed since Troth started.");
}

/** Ctrl+Tab: to the tab used last, and with Ctrl still held to the one used before that. */
export function walkTabs(direction: 1 | -1) {
  const tab = walkOn(direction);
  if (tab) activate(tab.id);
}

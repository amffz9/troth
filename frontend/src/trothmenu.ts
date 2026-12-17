// The menu of Troth itself: what belongs to no connection.
import { attentionCount } from "./attention";
import { newConnection } from "./connectionActions";
import { openAttention } from "./databaseActions";
import { refetchConnections } from "./heldViews";
import type { Menu, MenuItem } from "./menu";
import { groupItem, noContact } from "./menuitems";
import { openPalette } from "./palette";
import { choosePlace, newQuery } from "./queryActions";
import { fullNamesItem } from "./querymenu";
import { reopenQuery } from "./reopen";
import { setKeepsQueries } from "./savedQueries";
import { setSetting, themes } from "./settings";
import { textOf } from "./sqleditor";
import { changed, state } from "./store";
import { reopenItem } from "./tabmenu";

export function trothMenu(): Menu {
  const { theme, showDev } = state.settings;
  return {
    head: { title: "Troth", place: state.info?.version },
    groups: [
      [
        { label: "Search names…", keys: "Ctrl+K", run: () => openPalette("search") },
        { label: "Every action, by name…", keys: "Ctrl+Shift+P", run: () => openPalette("command") },
      ],
      [
        { label: "New connection…", keys: "Ctrl+N", run: newConnection },
        {
          label: "New query…",
          off: noContact(),
          run: () => choosePlace("New query in", (place) => newQuery(place)),
        },
        reopenItem(),
        closedQueriesItem(),
        { label: "What to look at", note: String(attentionCount()), run: openAttention },
        {
          label: "Reload the connection list",
          off: noContact(),
          run: () => void refetchConnections(), // asks the program only, and no server
        },
      ],
      [
        groupItem(),
        {
          label: "Show the word “dev” too",
          choice: "checkbox",
          on: showDev,
          run: () => setSetting("showDev", !showDev),
        },
        { label: "Close everything in the explorer", run: closeAllRows },
      ],
      [
        fullNamesItem(),
        {
          label: "Keep the texts of queries on disk",
          choice: "checkbox",
          on: state.keepsQueries,
          run: () => setKeepsQueries(!state.keepsQueries),
        },
      ],
      [
        {
          label: "Theme",
          items: themes.map(({ value, label }) => ({
            label,
            choice: "radio" as const,
            on: value === theme,
            run: () => setSetting("theme", value),
          })),
        },
      ],
    ],
  };
}

/** In characters, of the first line of a query. */
const LONGEST_NAME = 48;

function closedQueriesItem(): MenuItem {
  const closed = [...state.closedQueries].reverse();
  return {
    label: "Closed queries",
    note: closed.length ? String(closed.length) : undefined,
    off: closed.length ? undefined : "None was closed yet",
    items: closed.map(({ tab }) => {
      const firstLine = textOf(tab).trim().split("\n")[0];
      return {
        label: firstLine.length > LONGEST_NAME ? firstLine.slice(0, LONGEST_NAME) + "…" : firstLine,
        note: tab.placeWords,
        run: () => reopenQuery(tab),
      };
    }),
  };
}

function closeAllRows() {
  state.expanded.clear();
  changed();
}

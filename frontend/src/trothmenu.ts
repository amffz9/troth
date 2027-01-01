// The menu of Troth itself: what belongs to no connection.
import { attentionCount } from "./attention";
import { invoke } from "./bridge";
import { newConnection } from "./connectionActions";
import { openAttention } from "./databaseActions";
import { refetchConnections } from "./heldViews";
import type { Menu, MenuItem } from "./menu";
import { openEditorSettings, requestsOf } from "./editorActions";
import { openAssistantSettings } from "./mcpActions";
import { groupItem, noContact } from "./menuitems";
import { openPalette } from "./palette";
import { choosePlace, newQuery } from "./queryActions";
import { reopenQuery } from "./reopen";
import { setSetting, themes } from "./settings";
import { textOf } from "./sqleditor";
import { changed, state } from "./store";
import { suggestedQueriesItem } from "./suggestedQueries";
import { reopenItem } from "./tabmenu";
import { openReleasePage } from "./updates";
import { findSetting, openAbout, openSettings } from "./windowactions";

export function trothMenu(): Menu {
  const { theme } = state.settings;
  return {
    head: { title: "Troth", place: state.info?.version },
    groups: [
      [
        { label: "Search names…", icon: "search" as const, keys: "Ctrl+K", run: () => openPalette("search") },
        {
          label: "Every action, by name…",
          icon: "command" as const,
          keys: "Ctrl+Shift+P",
          run: () => openPalette("command"),
        },
      ],
      [
        { label: "New connection…", icon: "plug" as const, keys: "Ctrl+N", run: newConnection },
        {
          label: "New query…",
          icon: "query" as const,
          off: noContact(),
          run: () => choosePlace("New query in", (place) => newQuery(place)),
        },
        reopenItem(),
        closedQueriesItem(),
        suggestedQueriesItem(),
        {
          label: "What to look at",
          icon: "warn" as const,
          note: String(attentionCount()),
          run: openAttention,
        },
        {
          label: "Reload the connection list",
          icon: "refresh" as const,
          off: noContact(),
          run: () => void refetchConnections(), // asks the program only, and no server
        },
      ],
      [groupItem(), { label: "Close everything in the explorer", run: closeAllRows }],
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
      [
        { label: "Settings", icon: "gear" as const, keys: "Ctrl+,", run: openSettings },
        { label: "Find a setting…", run: findSetting },
        { label: "AI assistants (MCP)…", run: openAssistantSettings },
        {
          label: "Editors…",
          note: requestsOf(state.editors.view).length
            ? String(requestsOf(state.editors.view).length)
            : undefined,
          run: openEditorSettings,
        },
      ],
      [{ label: "About Troth", icon: "info" as const, run: openAbout }, ...newerVersionItems()],
      [{ label: "Quit Troth", off: noContact(), run: () => void invoke("quitProgram") }],
    ],
  };
}

/** Where to get a newer version, once a check has found one. */
function newerVersionItems(): MenuItem[] {
  const found = state.update.status;
  if (!found?.newer) return [];
  return [{ label: `Get Troth ${found.latest}…`, run: () => void openReleasePage() }];
}

/** In characters, of the first line of a query. */
const LONGEST_NAME = 48;

function closedQueriesItem(): MenuItem {
  const closed = [...state.closedQueries].reverse();
  return {
    label: "Closed queries",
    icon: "history" as const,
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

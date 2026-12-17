// The menu of Troth itself: what belongs to no connection.
import { attentionCount } from "./attention";
import { newConnection } from "./connectionActions";
import { openAttention } from "./databaseActions";
import { refetchConnections } from "./heldViews";
import type { Menu } from "./menu";
import { groupItem, noContact } from "./menuitems";
import { openPalette } from "./palette";
import { setSetting, themes } from "./settings";
import { changed, state } from "./store";
import { reopenItem } from "./tabmenu";
import { openSettings } from "./windowactions";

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
        reopenItem(),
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
      [{ label: "Settings", keys: "Ctrl+,", run: openSettings }],
    ],
  };
}

function closeAllRows() {
  state.expanded.clear();
  changed();
}

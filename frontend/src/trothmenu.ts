// The menu of Troth itself: what belongs to no connection.
import { attentionCount } from "./attention";
import { newConnection } from "./connectionActions";
import { openAttention } from "./databaseActions";
import { refetchConnections } from "./heldViews";
import { type MenuItem, openMenuUnder } from "./menu";
import { openPalette } from "./palettes";
import { setSetting, themes } from "./settings";
import { state } from "./store";

export function openTrothMenu(button: Element) {
  const { theme } = state.settings;
  const themeItems: MenuItem[] = themes.map(({ value, label }) => ({
    label,
    choice: "radio",
    on: value === theme,
    run: () => setSetting("theme", value),
  }));
  const groups: MenuItem[][] = [
    [{ label: "New connection…", keys: "Ctrl+N", run: newConnection }],
    [
      { label: "Search names…", keys: "Ctrl+K", run: () => openPalette("search") },
      { label: "Every action, by name…", keys: "Ctrl+Shift+P", run: () => openPalette("command") },
    ],
    [
      { label: "What to look at", note: String(attentionCount()), run: openAttention },
      { label: "Reload the connection list", run: () => void refetchConnections() },
      { label: "Theme", items: themeItems },
    ],
  ];
  openMenuUnder(button, groups, { title: "Troth", place: state.info?.version });
}

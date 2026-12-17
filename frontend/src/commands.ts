// Every action by name, for the command palette (design §7: every action is
// reachable by keyboard). The actions are those of the menus, so an action is
// written once and is called the same everywhere.
import { connectionMenu } from "./connectionmenu";
import { databaseMenu } from "./databasemenu";
import type { Menu, MenuItem } from "./menu";
import { showView } from "./objectActions";
import { activate, goToNextTab } from "./opentabs";
import { goStep } from "./reopen";
import { activeTab, dbView, state } from "./store";
import { tabMenu } from "./tabmenu";
import { viewsOf } from "./tabrow";
import { tabInFull } from "./tabtext";
import { trothMenu } from "./trothmenu";
import { find, focusFilter, focusPage, focusTree, refreshCurrent, toggleDetails } from "./windowactions";

export interface Command extends MenuItem {
  /** The thing it is about, with its place. */
  where: string;
}

/** on is the menu of what had the focus. It comes first, and also shows what cannot be done now. */
export function commands(on: Menu | undefined): Command[] {
  const tab = activeTab();
  const first = on ? commandsOf(on) : [];
  const about = new Set(first.map(({ where }) => where));
  const others: Command[] = [
    ...(tab ? commandsOf(tabMenu(tab), `The open tab, ${tabInFull(tab)}`) : []),
    ...ofWindow.map((item) => ({ ...item, where: "Troth" })),
    ...commandsOf(trothMenu(), "Troth"),
    ...state.tabs.map((open) => ({
      label: `Go to ${tabInFull(open)}`,
      where: "Open tabs",
      run: () => activate(open.id),
    })),
    ...state.conns.flatMap((connection) => [
      ...commandsOf(connectionMenu(connection)),
      ...(connection.databases ?? []).flatMap((listed) =>
        commandsOf(databaseMenu(connection, dbView(connection.profile.id, listed.id) ?? listed)),
      ),
    ]),
  ];
  return [...first, ...views(), ...others.filter((one) => one.off === undefined && !about.has(one.where))];
}

const ofWindow: MenuItem[] = [
  { label: "Back", keys: "Alt+Left", run: () => goStep(-1) },
  { label: "Forward", keys: "Alt+Right", run: () => goStep(1) },
  { label: "Next tab", keys: "Ctrl+PageDown", run: () => goToNextTab(1) },
  { label: "Previous tab", keys: "Ctrl+PageUp", run: () => goToNextTab(-1) },
  { label: "Go to the explorer", keys: "Ctrl+1", run: focusTree },
  { label: "Go to the page", keys: "Ctrl+2", run: focusPage },
  { label: "Filter the explorer", run: focusFilter },
  { label: "Find in the text, or filter the explorer", keys: "Ctrl+F", run: find },
  { label: "Read what is open or selected again", keys: "F5", run: refreshCurrent },
  { label: "Show or hide how things are known", keys: "Ctrl+I", run: toggleDetails },
];

/** The views of the open object, by the names they have on screen. */
function views(): Command[] {
  const tab = activeTab();
  if (tab?.kind !== "object") return [];
  return viewsOf(tab).map(([view, name]) => ({
    label: `Show ${name}`,
    where: "The open tab, " + tabInFull(tab),
    run: () => void showView(tab, view),
  }));
}

/** The entries of a menu. One of a submenu begins with the name of that, such as "Copy: Name". */
function commandsOf(menu: Menu, where = placeOf(menu)): Command[] {
  return menu.groups.flat().flatMap((item) => {
    if (!item.items || item.off !== undefined) return [{ ...item, where }];
    return item.items.map((inner) => ({ ...inner, label: `${item.label}: ${inner.label}`, where }));
  });
}

const placeOf = ({ head }: Menu) => [head?.title, head?.place].filter(Boolean).join(", ");

/** The commands in which every typed word occurs, in the order they were given. */
export function matching(all: Command[], query: string): Command[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  return all.filter(({ label, where }) => {
    const text = `${label} ${where}`.toLowerCase();
    return words.every((word) => text.includes(word));
  });
}

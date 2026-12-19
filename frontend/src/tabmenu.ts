// The menus of a tab and of a place, and what stands for the open page when
// nothing in it has a menu of its own.
import { connectionMenu } from "./connectionmenu";
import { databaseMenu } from "./databasemenu";
import type { Menu, MenuItem } from "./menu";
import { objectMenu } from "./objectmenu";
import { closeTabs, isPreview, keepTab, placeOfTab, tabsIn } from "./opentabs";
import { placeName } from "./places";
import { moveItem, queryMenu } from "./querymenu";
import { reopenClosed } from "./reopen";
import { conn, dbView, objectTitle, type Place, state, type Tab, tabPlace } from "./store";
import { tabInFull, tabName } from "./tabtext";
import { canReturnTo } from "./trail";
import { trothMenu } from "./trothmenu";

export function reopenItem(): MenuItem {
  const last = state.closed.findLast(({ tab }) => canReturnTo(tab));
  return {
    label: last ? `Reopen ${tabInFull(last.tab)}` : "Reopen what was closed",
    keys: "Ctrl+Shift+T",
    off: last ? undefined : "Nothing was closed yet",
    run: reopenClosed,
  };
}

export function tabMenu(tab: Tab): Menu {
  const beside = tabsIn(placeOfTab(tab));
  const others = beside.filter((open) => open !== tab);
  const toTheRight = beside.slice(beside.indexOf(tab) + 1);
  const place = tabPlace(tab);
  return {
    head: {
      title: tab.kind === "object" ? objectTitle(tab) : tabName(tab),
      place: place && placeName(place),
    },
    groups: [
      [
        { label: "Close", icon: "close" as const, keys: "Ctrl+W", run: () => closeTabs([tab]) },
        {
          label: "Close the others here",
          off: others.length ? undefined : "It is the only tab here",
          run: () => closeTabs(others),
        },
        {
          label: "Close those to the right",
          off: toTheRight.length ? undefined : "None is to the right",
          run: () => closeTabs(toTheRight),
        },
        reopenItem(),
      ],
      isPreview(tab) ? [{ label: "Keep this tab", run: () => keepTab(tab) }] : [],
      ...(tab.kind === "object" ? pageMenu(tab).groups.slice(1) : []),
      tab.kind === "query" ? [moveItem(tab)] : [],
    ],
  };
}

/** What can be done with the thing that a tab shows. */
export function pageMenu(tab: Tab): Menu {
  if (tab.kind === "object")
    return objectMenu(tab.profile, { key: tab.key, schema: tab.schema, name: tab.name });
  if (tab.kind === "query") return queryMenu(tab);
  const place = tabPlace(tab);
  return (place && menuOfPlace(place)) || trothMenu();
}

function menuOfPlace(place: Place): Menu | undefined {
  const connection = conn(place.profile);
  const database = place.db === undefined ? undefined : dbView(place.profile, place.db);
  return connection && (database ? databaseMenu(connection, database) : connectionMenu(connection));
}

/** The menu of a place: what its database or connection can do, and closing its tabs. */
export function placeMenu(id: string): Menu {
  const here = tabsIn(id);
  const elsewhere = state.tabs.filter((tab) => !here.includes(tab));
  const place = tabPlace(here[0]);
  const menu = (place && menuOfPlace({ profile: place.profile, db: place.db })) || { groups: [] };
  return {
    head: menu.head ?? { title: "Troth" },
    groups: [
      ...menu.groups,
      [
        { label: "Close all tabs here", note: String(here.length), run: () => closeTabs(here) },
        {
          label: "Close all tabs of other places",
          note: elsewhere.length ? String(elsewhere.length) : undefined,
          off: elsewhere.length ? undefined : "This is the only place",
          run: () => closeTabs(elsewhere),
        },
      ],
    ],
  };
}

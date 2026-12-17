// Which menu belongs to the thing that has the focus. The menu key and the
// right button ask each thing itself; this is for the list of actions, which is
// opened by a key and must know what was meant.
import { rowMenu } from "./explorermenu";
import type { Menu } from "./menu";
import { activeTab, state } from "./store";
import { pageMenu } from "./tabmenu";
import { currentRows } from "./treestate";

/** A function, because what can be done with the thing may change while the list is open. */
export function menuInFocus(): () => Menu | undefined {
  const tab = activeTab();
  if (state.area === "content" && tab) return () => pageMenu(tab);
  const { selected } = state;
  return () => {
    const row = currentRows().find(({ node }) => node === selected);
    return row && rowMenu(row);
  };
}

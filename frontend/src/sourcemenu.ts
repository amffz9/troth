// The menu of a definition or of generated DDL.
import type { Menu } from "./menu";
import { copyItem } from "./menuitems";
import { placeName } from "./places";
import { setSetting } from "./settings";
import { objectTitle, type ObjectTab, state, tabPlace, viewOf } from "./store";
import { find } from "./windowactions";

export function sourceMenu(tab: ObjectTab, element: HTMLElement): Menu {
  const { wrapSource } = state.settings;
  const selected = document.getSelection()?.toString() ?? "";
  return {
    head: { title: objectTitle(tab), place: placeName(tabPlace(tab)!) },
    groups: [
      [
        copyItem("Copy the selected text", selected, { keys: "Ctrl+C", off: "Nothing is selected" }),
        copyItem("Copy all", viewOf(tab)?.source?.definition.text),
        { label: "Select all", keys: "Ctrl+A", run: () => selectAllOf(element) },
      ],
      [{ label: "Find in this text…", keys: "Ctrl+F", run: find }],
      [
        {
          label: "Wrap long lines",
          choice: "checkbox",
          on: wrapSource,
          run: () => setSetting("wrapSource", !wrapSource),
        },
      ],
    ],
  };
}

export function selectAllOf(element: HTMLElement) {
  element.focus();
  document.getSelection()?.selectAllChildren(element);
}

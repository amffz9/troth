// The keys of the explorer, on the row that is selected.
import { rowMenu } from "./explorermenu";
import { nameOfKey } from "./keys";
import { runShortcut } from "./menu";
import { state } from "./store";
import { activateRow, toggle } from "./treeactions";
import { rowsAround, type Row } from "./treerows";
import { select } from "./treestate";

const PAGE = 15;

/** The shortcuts in the menu of a row that work on the selected row. */
const menuKeys = ["Shift+Enter", "Alt+Enter", "Ctrl+Q", "Ctrl+C", "Ctrl+Shift+C"];

export function handleTreeKey(event: KeyboardEvent, rows: Row[], selected: number) {
  const row = rows[selected] as Row | undefined;
  if (row && runShortcut(rowMenu(row), nameOfKey(event), menuKeys)) {
    event.preventDefault();
    return;
  }
  if (event.key === "Enter" && (event.ctrlKey || event.metaKey) && row) {
    activateRow(row, { keep: true });
    event.preventDefault();
    event.stopPropagation();
    return;
  }
  if (event.altKey || event.ctrlKey || event.metaKey || !rows.length) return;
  const move = (to: number) => select(rows[Math.max(0, Math.min(rows.length - 1, to))].node);
  switch (event.key) {
    case "ArrowDown":
      move(selected + 1);
      break;
    case "ArrowUp":
      move(selected - 1);
      break;
    case "Home":
      move(0);
      break;
    case "End":
      move(rows.length - 1);
      break;
    case "PageDown":
      move(selected + PAGE);
      break;
    case "PageUp":
      move(selected - PAGE);
      break;
    case "ArrowRight":
      if (row?.isOpen === false) toggle(row.node);
      else move(selected + 1);
      break;
    case "ArrowLeft":
      if (row?.isOpen && state.expanded.has(row.node)) toggle(row.node);
      else if (row?.parent !== undefined) move(rowsAround(rows, selected).at(-1)!);
      break;
    case "Enter":
      if (row) activateRow(row);
      break;
    default:
      if (event.key.length !== 1 || event.key === " ") return;
      goToLetter(rows, selected, event.key.toLowerCase());
  }
  event.preventDefault();
}

/** A letter goes to the next row whose name begins with it. */
function goToLetter(rows: Row[], selected: number, letter: string) {
  for (let step = 1; step <= rows.length; step++) {
    const row = rows[(selected + step) % rows.length];
    if (rowName(row).toLowerCase().startsWith(letter)) return select(row.node);
  }
}

function rowName(row: Row): string {
  switch (row.kind) {
    case "conn":
      return row.connection.profile.label;
    case "db":
      return row.database.name;
    case "obj":
      return row.object.object.name;
    case "note":
      return "";
    default:
      return row.title;
  }
}

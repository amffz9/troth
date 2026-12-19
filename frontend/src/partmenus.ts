// What can be done with the parts of a table: its columns, indexes, keys,
// checks and triggers.
import type { Menu } from "./menu";
import { checkChangeItem, columnChangeItems, edgeChangeItem, indexChangeItem } from "./changemenu";
import { copyItem, copyMenu } from "./menuitems";
import { edgeItem } from "./objectmenu";
import { openPalette } from "./palette";
import { placeName } from "./places";
import { joinCondition } from "./sqlnames";
import { conn, dbView } from "./store";
import { joinNames, qualifiedName, quoteName } from "./text";
import type { Check, Column, Definition, Edge, Index, ObjectView, Trigger } from "./types";

/** A part is named with its table and its place, so that a menu never stands for a namesake. */
function partMenu(view: ObjectView, name: string, groups: Menu["groups"]): Menu {
  const { schema, name: table } = view.detail!.object;
  const place = placeName({ profile: view.profile, db: view.key.db });
  return {
    head: {
      title: name,
      place: `${place}, ${qualifiedName(schema, table)}`,
      readOnly: dbView(view.profile, view.key.db)?.readOnly,
      tag: dbView(view.profile, view.key.db)?.tag,
    },
    groups,
  };
}

const textOf = (definition: Definition) =>
  copyItem("", definition.text, {
    off: definition.state === "hidden" ? "Hidden from this login" : "It has none",
  });

export function columnMenu(view: ObjectView, column: Column): Menu {
  const keys = (view.foreignKeys ?? []).filter((edge) => edge.from.columns?.includes(column.name));
  const { schema, name } = view.detail!.object;
  const type = `${quoteName(column.name)} ${column.type} ${column.nullable ? "NULL" : "NOT NULL"}`;
  return partMenu(view, column.name, [
    [
      ...keys.map((edge) =>
        edgeItem(view.profile, edge.to, `Go to ${qualifiedName(edge.to.schema, edge.to.name)}`),
      ),
      { label: "Find this column name elsewhere…", run: () => openPalette("search", column.name) },
    ],
    [
      copyMenu(
        copyItem("Name", column.name, { keys: "Ctrl+C" }),
        copyItem("Qualified name", `${qualifiedName(schema, name)}.${quoteName(column.name)}`, {
          keys: "Ctrl+Shift+C",
        }),
        copyItem("Name and type", type),
        { ...textOf(column.default), label: "Default" },
        ...(column.computed.state === "absent" ? [] : [{ ...textOf(column.computed), label: "Computed as" }]),
        copyItem("Collation", column.collation, { off: "The server gave none" }),
        ...keys.map((edge) => joinItem(edge, view.profile)),
      ),
    ],
    columnChangeItems(view, column),
  ]);
}

const joinItem = (edge: Edge, profile: string) =>
  copyItem(`JOIN condition of ${edge.name}`, joinCondition(edge, conn(profile)?.profile.engine), {
    off: "Not every name in it is known",
  });

/** to is the end that the key is followed to. */
export function edgeMenu(view: ObjectView, edge: Edge, to: "from" | "to"): Menu {
  const end = edge[to];
  return partMenu(view, edge.name, [
    [{ ...edgeItem(view.profile, end, `Go to ${qualifiedName(end.schema, end.name)}`), keys: "Enter" }],
    [copyMenu(copyItem("Name", edge.name, { keys: "Ctrl+C" }), joinItem(edge, view.profile))],
    edgeChangeItem(view, edge, to),
  ]);
}

export function indexMenu(view: ObjectView, index: Index): Menu {
  const columns = (index.parts ?? []).filter((part) => part.kind === "column" && !part.included);
  return partMenu(view, index.name, [
    [
      copyMenu(
        copyItem("Name", index.name, { keys: "Ctrl+C" }),
        copyItem("Key columns", joinNames(columns.map((part) => part.text))),
        { ...textOf(index.filter), label: "Filter" },
      ),
    ],
    indexChangeItem(view, index),
  ]);
}

export const checkMenu = (view: ObjectView, check: Check): Menu =>
  partMenu(view, check.name, [
    [
      copyMenu(copyItem("Name", check.name, { keys: "Ctrl+C" }), {
        ...textOf(check.definition),
        label: "Expression",
      }),
    ],
    checkChangeItem(view, check),
  ]);

export const triggerMenu = (view: ObjectView, trigger: Trigger): Menu =>
  partMenu(view, trigger.name, [[copyItem("Copy name", trigger.name, { keys: "Ctrl+C" })]]);

// The menu of each kind of row in the explorer.
import { connectionMenu } from "./connectionmenu";
import { databaseMenu } from "./databasemenu";
import type { Menu } from "./menu";
import { copyItem, copyMenu, groupItem } from "./menuitems";
import { objectMenu } from "./objectmenu";
import { placeName } from "./places";
import { toggle } from "./treeactions";
import { type GroupRow, type Row, rowPlace } from "./treerows";
import { qualifiedName } from "./text";
import { trothMenu } from "./trothmenu";
import { newTableItem } from "./changemenu";

export function rowMenu(row: Row): Menu {
  switch (row.kind) {
    case "conn":
      return connectionMenu(row.connection);
    case "db":
      return databaseMenu(row.connection, row.database);
    case "obj":
      return objectMenu(row.connection.profile.id, row.object.object);
    case "schema":
    case "kind":
      return groupMenu(row);
    case "note":
      return row.database ? databaseMenu(row.connection, row.database) : trothMenu();
  }
}

function groupMenu(row: GroupRow): Menu {
  const { title, schema, objects, database } = row;
  const inSchema = row.kind === "kind" && schema !== "" ? `, ${schema}` : "";
  return {
    head: {
      title,
      place: placeName(rowPlace(row)) + inSchema,
      readOnly: database.readOnly,
      tag: database.tag,
    },
    groups: [
      [{ label: row.isOpen ? "Close" : "Open", keys: "Enter", run: () => toggle(row.node) }],
      row.kind === "schema" ? [newTableItem(row.connection.profile.id, database.id, row.schema)] : [],
      [
        copyMenu(
          ...(row.kind === "schema" ? [copyItem("Name", title, { keys: "Ctrl+C" })] : []),
          copyItem(
            "All object names",
            () => objects.map(({ object }) => qualifiedName(object.schema, object.name)).join("\n"),
            { note: objects.length.toLocaleString("en") },
          ),
        ),
      ],
      [groupItem()],
    ],
  };
}

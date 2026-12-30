// What can be done with a table, a view or another object, wherever it is
// shown. What needs its columns or keys can run once they are held, which they
// are while the object is open.
import { openFound } from "./lookupActions";
import type { Menu, MenuItem } from "./menu";
import { copyItem, copyMenu, detailsItem, noRead, queryItem } from "./menuitems";
import { showInExplorer } from "./navigation";
import { openObject, readObject } from "./objectActions";
import { findElsewhere } from "./palette";
import { placeName } from "./places";
import { queryObject, showRows } from "./queryActions";
import { selectList, selectStatement, tableName } from "./sqlnames";
import { conn, dbView, type ObjectTab, openObjectTab, viewOf } from "./store";
import { joinNames, qualifiedName } from "./text";
import type { DbObject, Edge, EdgeEnd } from "./types";
import { endText } from "./edgetext";
import { tableChangeMenu } from "./changemenu";

const NOT_HELD = "Open it first: they are not read yet";

export function objectMenu(profileId: string, object: DbObject): Menu {
  const { key, schema, name } = object;
  const place = { profile: profileId, db: key.db, key };
  const tab = openObjectTab(profileId, key);
  return {
    head: {
      title: qualifiedName(schema, name),
      place: placeName(place),
      readOnly: dbView(profileId, key.db)?.readOnly,
      tag: dbView(profileId, key.db)?.tag,
    },
    groups: [
      opening(profileId, object),
      querying(profileId, object),
      key.class === "table" ? neighbours(profileId, tab) : [],
      key.class === "table" ? [tableChangeMenu(profileId, object)] : [],
      [copying(object, tab, conn(profileId)?.profile.engine)],
      [
        readAgain(profileId, object, tab),
        {
          label: "Show in explorer",
          icon: "explorer" as const,
          keys: "Alt+F1",
          run: () => showInExplorer(place),
        },
        detailsItem(place),
      ],
    ],
  };
}

function opening(profileId: string, object: DbObject): MenuItem[] {
  const { key, schema, name } = object;
  const isTable = key.class === "table";
  const open = (view: "source" | "neighbours") => () =>
    void openObject(profileId, key, schema, name, { view });
  const shown = qualifiedName(schema, name);
  return [
    { label: "Open", icon: "folder" as const, keys: "Enter", run: () => void openFound(profileId, object) },
    {
      label: "Open in a new tab",
      icon: "plus" as const,
      keys: "Ctrl+Enter",
      run: () => void openFound(profileId, object, { keep: true }),
    },
    {
      icon: "query",
      label: isTable ? "Open generated DDL" : "Open definition",
      keys: "Shift+Enter",
      run: open("source"),
    },
    ...(isTable ? [{ label: "Show neighbours", icon: "schema" as const, run: open("neighbours") }] : []),
    {
      icon: "search",
      label: `Find ${shown} in other databases…`,
      run: () => findElsewhere(profileId, object),
    },
  ];
}

/** Only tables and views have rows, and a procedure is called. */
function querying(profileId: string, object: DbObject): MenuItem[] {
  const { key } = object;
  const database = dbView(profileId, key.db);
  if (!database) return [];
  if (key.class === "procedure")
    return [queryItem("Write a call of it", database, () => queryObject(profileId, object))];
  if (key.class !== "table" && key.class !== "view") return [];
  return [
    {
      label: "Show its first rows",
      icon: "table" as const,
      keys: "Alt+Enter",
      off: noRead(database),
      run: () => void showRows(profileId, object),
    },
    queryItem(`Query this ${key.class}`, database, () => queryObject(profileId, object)),
  ];
}

function neighbours(profileId: string, tab: ObjectTab | undefined): MenuItem[] {
  const view = tab && viewOf(tab);
  const list = (
    label: string,
    icon: "to" | "from",
    edges: Edge[] | null | undefined,
    end: (edge: Edge) => EdgeEnd,
  ): MenuItem => {
    if (!edges?.length) return { label, icon, off: view ? "None that is known here" : NOT_HELD };
    return {
      label,
      icon,
      note: String(edges.length),
      items: edges.map((edge) => edgeItem(profileId, end(edge))),
    };
  };
  return [
    list("Referenced by", "from", view?.referencedBy, (edge) => edge.from),
    list("References", "to", view?.foreignKeys, (edge) => edge.to),
  ];
}

/** Opens the table at one end of a foreign key. */
export function edgeItem(profileId: string, end: EdgeEnd, label?: string): MenuItem {
  const name = end.state === "resolved" ? qualifiedName(end.schema, end.name) : endText(end);
  return {
    label: label ?? `${name} (${joinNames(end.columns)})`,
    off: end.state === "resolved" ? undefined : end.reason || endText(end),
    run: () => void openObject(profileId, end.key, end.schema, end.name),
  };
}

function copying(object: DbObject, tab: ObjectTab | undefined, engine?: string): MenuItem {
  const { key, schema, name } = object;
  const view = tab && viewOf(tab);
  const columns = view?.detail?.columns;
  const definition = view?.source?.definition;
  const isHidden = definition?.state === "hidden";
  return copyMenu(
    copyItem("Name", name, { keys: "Ctrl+C" }),
    copyItem("Qualified name", qualifiedName(schema, name), { keys: "Ctrl+Shift+C" }),
    ...(["table", "view"].includes(key.class)
      ? [
          copyItem("Columns for a SELECT", columns?.length ? selectList(columns, engine) : undefined, {
            off: NOT_HELD,
          }),
          copyItem(
            "SELECT statement",
            columns?.length
              ? selectStatement(tableName(undefined, schema, name, engine), columns, engine)
              : undefined,
            {
              off: NOT_HELD,
            },
          ),
        ]
      : []),
    copyItem(key.class === "table" ? "Generated DDL" : "Definition", definition?.text, {
      off: isHidden ? "The server hides it from this login" : "Its text is not read yet",
    }),
  );
}

function readAgain(profileId: string, object: DbObject, tab: ObjectTab | undefined): MenuItem {
  const database = dbView(profileId, object.key.db);
  return {
    label: "Read again",
    icon: "refresh" as const,
    keys: "F5",
    off: !tab ? "It is read when you open it" : database && noRead(database),
    run: () => tab && void readObject(tab),
  };
}

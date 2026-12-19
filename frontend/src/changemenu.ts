// The entries that change structure, for the menus of a database, a schema, a
// table and its parts. Each opens a form; nothing changes before the plan has
// been reviewed and confirmed. On a database that is read-only in Troth they
// stay in the menu and say why they cannot be used.
import { openChange, type ChangeTarget } from "./changeActions";
import type { ChangeDraft } from "./changedraft";
import type { MenuItem } from "./menu";
import { noContact, noRead } from "./menuitems";
import { dbView } from "./store";
import type { ChangeKind, Check, Column, DbObject, Edge, Index, ObjectView } from "./types";

/** Why the structure of a database cannot be changed from here now. */
export function noChange(profileId: string, db: string): string | undefined {
  const database = dbView(profileId, db);
  if (!database) return noContact() ?? "The database is not listed now";
  return (
    noRead(database) ??
    (database.readOnly
      ? `${database.name} is read-only in Troth. Allow changes for it first, under Queries`
      : undefined)
  );
}

const item = (
  label: string,
  target: ChangeTarget,
  kind: ChangeKind,
  values?: Partial<ChangeDraft>,
): MenuItem => ({
  label,
  off: noChange(target.profile, target.db),
  run: () => openChange(target, kind, values),
});

/** "New table…" in a database, or in one of its schemas. */
export const newTableItem = (profileId: string, db: string, schema = ""): MenuItem =>
  item(schema ? `New table in ${schema}…` : "New table…", { profile: profileId, db }, "create-table", {
    schema,
  });

const tableTarget = (profileId: string, object: DbObject): ChangeTarget => ({
  profile: profileId,
  db: object.key.db,
  table: { key: object.key, schema: object.schema, name: object.name },
});

/** The actions shared by the structure toolbar and the table's context menu. */
export function tableChangeActions(profileId: string, object: DbObject) {
  const target = tableTarget(profileId, object);
  const addColumn = item("Add column…", target, "add-column");
  const add: MenuItem[] = [
    { ...item("Add index…", target, "create-index"), icon: "index" },
    { ...item("Add foreign key…", target, "add-foreign-key"), icon: "to" },
    { ...item("Add primary key…", target, "add-primary-key"), icon: "key" },
    { ...item("Add unique constraint…", target, "add-unique"), icon: "key" },
    { ...item("Add check…", target, "add-check"), icon: "check" },
  ];
  const rename: MenuItem = {
    ...item("Rename table…", target, "rename-table", { newName: object.name }),
    icon: "edit",
  };
  const drop: MenuItem = { ...item("Delete table…", target, "drop-table"), icon: "trash" };
  return { addColumn, add, rename, drop };
}

export function tableChangeMenu(profileId: string, object: DbObject): MenuItem {
  const off = noChange(profileId, object.key.db);
  if (off) return { label: "Change structure", icon: "edit" as const, off };
  const { addColumn, add, rename, drop } = tableChangeActions(profileId, object);
  return { label: "Change structure", icon: "edit" as const, items: [addColumn, ...add, rename, drop] };
}

const viewTarget = (view: ObjectView): ChangeTarget => ({
  profile: view.profile,
  db: view.key.db,
  table: { key: view.key, schema: view.detail!.object.schema, name: view.detail!.object.name },
});

export function columnChangeItems(view: ObjectView, column: Column): MenuItem[] {
  if (view.key.class !== "table" || !view.detail) return [];
  const target = viewTarget(view);
  const current = {
    name: column.name,
    type: column.type,
    nullable: column.nullable,
    default: column.default.state === "present" ? (column.default.text ?? "") : "",
    identity: false,
    existingIdentity: !!column.identity,
    seed: "1",
    increment: "1",
  };
  return [
    item("Change…", target, "alter-column", { column: column.name, columns: [current] }),
    item("Rename…", target, "rename-column", { column: column.name, newName: column.name }),
    item("Delete…", target, "drop-column", { column: column.name }),
  ];
}

export function indexChangeItem(view: ObjectView, index: Index): MenuItem[] {
  if (view.key.class !== "table" || !view.detail) return [];
  const kind: ChangeKind = index.primaryKey
    ? "drop-primary-key"
    : index.uniqueConstraint
      ? "drop-unique"
      : "drop-index";
  const label = index.primaryKey
    ? "Delete primary key…"
    : index.uniqueConstraint
      ? "Delete unique constraint…"
      : "Delete index…";
  return [item(label, viewTarget(view), kind, { name: index.name })];
}

/** A foreign key is deleted from the table it begins at. */
export function edgeChangeItem(view: ObjectView, edge: Edge, to: "from" | "to"): MenuItem[] {
  if (to !== "to" || view.key.class !== "table" || !view.detail) return [];
  return [item("Delete foreign key…", viewTarget(view), "drop-foreign-key", { name: edge.name })];
}

export function checkChangeItem(view: ObjectView, check: Check): MenuItem[] {
  if (view.key.class !== "table" || !view.detail) return [];
  return [item("Delete check…", viewTarget(view), "drop-check", { name: check.name })];
}

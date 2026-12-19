// The explorer as a flat list of rows, built from what the core returned. A
// flat list is what lets 15,000 tables scroll smoothly (design §7): only the
// rows in view are drawn.
import { connNode, dbKey, dbNode, infoNode, kindNode, objNode, schemaNode } from "./ids";
import { isUnconfirmed, type Place, refusingOne, type State, heldNames } from "./store";
import type { ConnectionView, DatabaseView, ObjectRow } from "./types";
import { classGroups } from "./words";
import { namesId } from "./heldViews";
import { loadNames } from "./nameActions";
import { isTrouble, unitState } from "./states";
import { objectsToList } from "./tableParts";

interface RowBase {
  node: string;
  depth: number;
  /** The row it stands under, as an index in the list. */
  parent?: number;
  isOpen?: boolean;
}
export interface ConnectionRow extends RowBase {
  kind: "conn";
  connection: ConnectionView;
}
export interface DatabaseRow extends RowBase {
  kind: "db";
  connection: ConnectionView;
  database: DatabaseView;
}
/** A schema, or one kind of object in it. */
export interface GroupRow extends RowBase {
  kind: "schema" | "kind";
  connection: ConnectionView;
  database: DatabaseView;
  title: string;
  schema: string;
  objects: ObjectRow[];
  /** Read from the database seen before. */
  isHistory: boolean;
}
export interface ObjRow extends RowBase {
  kind: "obj";
  connection: ConnectionView;
  database: DatabaseView;
  object: ObjectRow;
  isHistory: boolean;
}
/** A line that is no thing of its own, such as why there is nothing to show. */
export interface NoteRow extends RowBase {
  kind: "note";
  connection: ConnectionView;
  database?: DatabaseView;
  text: string;
  /** What Enter does on it. */
  run?: () => void;
}
export type Row = ConnectionRow | DatabaseRow | GroupRow | ObjRow | NoteRow;

type NewRow<R> = R extends Row ? Omit<R, "parent"> : never;

/** Collects the rows and gives each the index of the row it stands under. */
class RowList {
  readonly rows: Row[] = [];
  private readonly lastAtDepth: number[] = [];

  add(row: NewRow<Row>) {
    const parent = row.depth > 0 ? this.lastAtDepth[row.depth - 1] : undefined;
    this.lastAtDepth[row.depth] = this.rows.length;
    this.rows.push({ ...row, parent } as Row);
  }
}

/** The rows to draw. With a filter, everything that leads to a name it finds is open. */
export function flatten(appState: State): Row[] {
  const list = new RowList();
  const filter = filterText(appState);
  for (const connection of appState.conns) addConnection(list, appState, connection, filter);
  return list.rows;
}

export const filterText = (appState: State) => appState.filter.trim().toLowerCase();

export function explorerSelection(connection: ConnectionView) {
  const { onlyLoadNamed, showUnselected, namedDatabases } = connection.profile;
  return onlyLoadNamed && !showUnselected && !connection.engine?.fileBased ? new Set(namedDatabases) : null;
}
function addConnection(list: RowList, appState: State, connection: ConnectionView, filter: string) {
  const profileId = connection.profile.id;
  const node = connNode(profileId);
  const selected = explorerSelection(connection);
  const found = (connection.databases ?? [])
    .filter((db) => !selected || selected.has(db.name))
    .map((listed) => {
      const names = heldNames(profileId, listed.id);
      const objects = objectsToList(names);
      const matches = filter ? objects.filter((row) => fullName(row).includes(filter)) : objects;
      return { database: refusingOne(listed, names?.database), names, matches };
    })
    .filter((found) => !filter || found.matches.length || found.database.name.toLowerCase().includes(filter));
  if (filter && !found.length && !connection.profile.label.toLowerCase().includes(filter)) return;

  const isOpen = appState.expanded.has(node) || (!!filter && found.length > 0);
  list.add({ kind: "conn", node, depth: 0, isOpen, connection });
  if (!isOpen) return;
  for (const { database, names, matches } of found) {
    const databaseNode = dbNode(profileId, database.id);
    const databaseIsOpen = appState.expanded.has(databaseNode) || (!!filter && matches.length > 0);
    list.add({ kind: "db", node: databaseNode, depth: 1, isOpen: databaseIsOpen, connection, database });
    if (!databaseIsOpen) continue;
    if (!names) {
      if (!filter && appState.names.has(dbKey(profileId, database.id)))
        list.add({
          kind: "note",
          node: infoNode(profileId, database.id, "other-generation"),
          depth: 2,
          connection,
          database,
          text: "The names are being read.",
        });
      continue;
    }
    if (!filter) addNotes(list, appState, connection, database, names.history);
    // What may not be shown now is not shown, unless the core sends it as history.
    if (database.show.allow || names.history)
      addObjects(list, appState, { connection, database, isHistory: names.history }, matches, !!filter);
  }
}

const fullName = (row: ObjectRow) => `${row.object.schema}.${row.object.name}`.toLowerCase();

/** Why a database has nothing under it, or nothing current. */
function addNotes(
  list: RowList,
  appState: State,
  connection: ConnectionView,
  database: DatabaseView,
  history: boolean,
) {
  const profileId = connection.profile.id;
  const note = (what: string, text: string, run?: () => void) =>
    list.add({
      kind: "note",
      node: infoNode(profileId, database.id, what),
      depth: 2,
      connection,
      database,
      text,
      run,
    });
  const outdated = appState.outdated.get(namesId(profileId, database.id));
  if (outdated !== undefined && appState.contactLost === undefined)
    note("outdated", `These names may be out of date. The window keeps trying: ${outdated}`);
  if (history) note("history", "Read from the database seen before. Not current.");
  else if (!database.show.allow) note("refused", database.show.reason ?? "");
  else if (database.names.state === "not-loaded") {
    if (database.read.allow)
      note("not-read", "The names are not read yet. Enter reads them.", () => {
        void loadNames(profileId, database.id);
      });
    else note("not-read", database.read.reason ?? "The names are not read yet.");
  }
}

interface Holder {
  connection: ConnectionView;
  database: DatabaseView;
  isHistory: boolean;
}

/** The schemas of a database, and in each the kinds and their objects. Objects without a schema come last. */
function addObjects(
  list: RowList,
  appState: State,
  holder: Holder,
  objects: ObjectRow[],
  everythingOpen: boolean,
) {
  const profileId = holder.connection.profile.id;
  const db = holder.database.id;
  const bySchema = Map.groupBy(objects, (row) => row.object.schema);
  const preferred = holder.connection.profile.engine === "postgres" ? "public" : "dbo";
  const schemas = [...bySchema.keys()].sort((a, b) => compareSchemas(a, b, preferred));
  for (const schema of schemas) {
    const inSchema = bySchema.get(schema)!;
    let depth = 2;
    if (schema !== "") {
      const node = schemaNode(profileId, db, schema);
      const isOpen = everythingOpen || appState.expanded.has(node);
      list.add({ ...holder, kind: "schema", node, depth, isOpen, title: schema, schema, objects: inSchema });
      if (!isOpen) continue;
      depth = 3;
    }
    const byClass = Map.groupBy(inSchema, (row) => row.object.key.class);
    for (const [objectClass, title] of classGroups(byClass.keys())) {
      const ofClass = byClass.get(objectClass)!;
      // Objects without a schema always stand under their kind, which says what they are.
      const grouped = appState.settings.groupByKind || schema === "";
      if (grouped) {
        const node = kindNode(profileId, db, schema, objectClass);
        const isOpen = everythingOpen || appState.expanded.has(node);
        list.add({ ...holder, kind: "kind", node, depth, isOpen, title, schema, objects: ofClass });
        if (!isOpen) continue;
      }
      for (const object of ofClass)
        list.add({
          ...holder,
          kind: "obj",
          node: objNode(profileId, object.object.key),
          depth: grouped ? depth + 1 : depth,
          object,
        });
    }
  }
}

/** Show the usual schema first and unqualified objects last. */
function compareSchemas(a: string, b: string, preferred: string): number {
  const rank = (schema: string) => (schema === preferred ? 0 : schema === "" ? 2 : 1);
  return rank(a) - rank(b) || (a < b ? -1 : a > b ? 1 : 0);
}

// ---- what a row stands for -----------------------------------------------------

export function rowPlace(row: Row): Place {
  const profile = row.connection.profile.id;
  if (row.kind === "obj") return { profile, db: row.database.id, key: row.object.object.key };
  return row.kind === "conn" || !row.database ? { profile } : { profile, db: row.database.id };
}

/** The state of an object as its row can know it. Its names view says whether that is confirmed. */
export function objectRowState(row: Pick<ObjRow, "connection" | "database" | "object">) {
  const unconfirmed = isUnconfirmed(namesId(row.connection.profile.id, row.database.id));
  return unitState(row.object, unconfirmed);
}

/** How many objects somebody should look at. A closed row says so, so that nothing hides in it. */
export const troubleIn = (objects: ObjectRow[]) =>
  objects.reduce((count, row) => count + (isTrouble(unitState(row, false)) ? 1 : 0), 0);

/** The rows a row stands under, from the outermost. */
export function rowsAround(rows: Row[], index: number): number[] {
  const around: number[] = [];
  for (let parent = rows[index]?.parent; parent !== undefined; parent = rows[parent].parent)
    around.unshift(parent);
  return around;
}

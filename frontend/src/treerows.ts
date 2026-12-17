// The explorer as a flat list of rows, built from what the core returned, and
// each row described in words. A flat list is what lets 5,000 tables scroll
// smoothly (design §7): only the rows in view are drawn.
import {
  connNode,
  dbKey,
  dbNode,
  infoNode,
  isUnconfirmed,
  objNode,
  refusingOne,
  schemaNode,
  type State,
} from "./store";
import { joinNames, qualifiedName, vis } from "./text";
import type { ConnectionView, DatabaseView, ObjectRow, UnreadKind } from "./types";
import {
  availabilityWord,
  classWord,
  connectionWord,
  counted,
  identityWord,
  introspectionWords,
  retryText,
  unconfirmedReason,
  unitLabel,
  unverifiedTLSWord,
  type Tone,
} from "./words";
import { CONNECTIONS, connectionsUnconfirmed, namesId } from "./heldViews";
import { introspect, loadNames, stopIntrospection } from "./nameActions";
import { objectsToList } from "./tableParts";
import { openApproval } from "./approvalActions";

export type Row =
  | { kind: "conn"; node: string; depth: 0; c: ConnectionView }
  | { kind: "db"; node: string; depth: 1; c: ConnectionView; d: DatabaseView; view: string }
  | {
      kind: "schema";
      node: string;
      depth: 2;
      c: ConnectionView;
      d: DatabaseView;
      name: string;
      count: number;
    }
  | {
      kind: "obj";
      node: string;
      depth: number;
      c: ConnectionView;
      d: DatabaseView;
      o: ObjectRow;
      view: string;
    }
  | {
      kind: "info";
      node: string;
      depth: number;
      text: string;
      tone: Tone;
      run?: () => void;
      runLabel?: string;
      runAbout?: string;
    }
  | { kind: "notread"; node: string; depth: number; items: UnreadKind[] };

/**
 * The rows to draw. A database row uses the connection list and, once its names
 * are held, the names view too (refusingOne). view is the id of the held view a
 * row's state came from, so a view that is out of date shows on its rows.
 */
export function flatten(appState: State): Row[] {
  const rows: Row[] = [];
  const filterText = appState.filter.trim().toLowerCase();
  for (const connection of appState.conns) {
    const profileId = connection.profile.id;
    const connectionNode = connNode(profileId);
    rows.push({ kind: "conn", node: connectionNode, depth: 0, c: connection });
    if (!appState.expanded.has(connectionNode) && !filterText) continue;
    for (const listed of connection.databases ?? []) {
      const namesView = appState.names.get(dbKey(profileId, listed.id));
      const d = refusingOne(listed, namesView?.database);
      const place = `${d.name} on ${connection.profile.label}`;
      const databaseNode = dbNode(profileId, d.id);
      const objs = objectsToList(namesView);
      const matches = filterText
        ? objs.filter((objectRow) =>
            (objectRow.object.schema + "." + objectRow.object.name).toLowerCase().includes(filterText),
          )
        : objs;
      if (filterText && !matches.length && !d.name.toLowerCase().includes(filterText)) continue;
      const outdated = appState.outdated.get(namesId(profileId, d.id));
      rows.push({
        kind: "db",
        node: databaseNode,
        depth: 1,
        c: connection,
        d,
        view: outdated === undefined ? CONNECTIONS : namesId(profileId, d.id),
      });
      if (!appState.expanded.has(databaseNode) && !filterText) continue;
      const info = (what: string) => ({
        kind: "info" as const,
        node: infoNode(profileId, d.id, what),
        depth: 2,
      });
      if (outdated !== undefined && appState.contactLost === undefined) {
        rows.push({
          ...info("outdated"),
          text: `MAY BE OUT OF DATE. The window keeps trying: ${outdated}`,
          tone: "warn",
        });
      }
      if (!namesView) continue;
      if (!d.show.allow) {
        const review = d.identity !== "matching" && d.identity !== "not-listed";
        rows.push({
          ...info("refused"),
          text: d.show.reason ?? "",
          tone: "warn",
          run: review ? () => void openApproval(profileId) : undefined,
          runLabel: "Review",
          runAbout: place,
        });
        if (!namesView.history) continue;
      }
      if (namesView.history)
        rows.push({
          ...info("history"),
          text: "HISTORY: earlier data, read before the identity changed. Not current.",
          tone: "bad",
        });
      if (d.names.error) rows.push({ ...info("error"), text: d.names.error, tone: "bad" });
      if (d.names.state === "not-loaded" && !namesView.history) {
        rows.push({
          ...info("not-loaded"),
          text: d.read.allow ? "Names not loaded." : (d.read.reason ?? "Names not loaded."),
          tone: "quiet",
          run: d.read.allow ? () => void loadNames(profileId, d.id) : undefined,
          runLabel: "Load names",
          runAbout: place,
        });
      }
      const progress = introspectionWords(d);
      if (progress) {
        const running = d.introspection.running;
        rows.push({
          ...info("introspection"),
          text: progress,
          tone: "quiet",
          run: () => void (running ? stopIntrospection : introspect)(profileId, d.id),
          runLabel: running ? "Stop" : "Read the rest",
          runAbout: place,
        });
      }
      const bySchema = new Map<string, ObjectRow[]>();
      const usedSchemas = new Set(objs.map((objectRow) => objectRow.object.schema));
      const schemaNames = (namesView.schemas ?? []).map((schema) => schema.name);
      for (const name of schemaNames) if (usedSchemas.has(name)) bySchema.set(name, []);
      for (const objectRow of matches) {
        if (!bySchema.has(objectRow.object.schema)) bySchema.set(objectRow.object.schema, []);
        bySchema.get(objectRow.object.schema)!.push(objectRow);
      }
      for (const [name, list] of bySchema) {
        if (filterText && !list.length) continue;
        const schemaNodeId = schemaNode(profileId, d.id, name);
        rows.push({
          kind: "schema",
          node: schemaNodeId,
          depth: 2,
          c: connection,
          d,
          name,
          count: list.length,
        });
        if (!appState.expanded.has(schemaNodeId) && !filterText) continue;
        for (const objectRow of list)
          rows.push({
            kind: "obj",
            node: objNode(profileId, objectRow.object.key),
            depth: 3,
            c: connection,
            d,
            o: objectRow,
            view: namesId(profileId, d.id),
          });
      }
      const emptySchemas = schemaNames.filter((name) => !usedSchemas.has(name));
      if (namesView.notRead?.length)
        rows.push({
          kind: "notread",
          node: infoNode(profileId, d.id, "not-read"),
          depth: 2,
          items: namesView.notRead,
        });
      if (emptySchemas.length && !filterText) {
        // Not "0 objects": sys, for one, has objects, and the core does not list them.
        rows.push({
          ...info("empty-schemas"),
          text: `no user objects listed in: ${joinNames(emptySchemas)} (${counted(emptySchemas.length, "schema")})`,
          tone: "quiet",
        });
      }
    }
  }
  return rows;
}

/** The name of a group of objects. Only database-level triggers are in no schema. */
export const schemaTitle = (name: string) => name || "database triggers";

/**
 * Why an object's row is marked as it is. A row that holds nothing has nothing
 * stale: why its names are old is said once, on the database's row.
 */
export function rowReasons(objectRow: ObjectRow): string {
  return objectRow.state === "not-loaded" ? "" : (objectRow.mark?.reasons ?? []).join(" ");
}

/** A database's state in a sentence: the first thing the user should know. */
export function dbNote(database: DatabaseView): string {
  if (retryText(database.names.attempt)) return retryText(database.names.attempt);
  if (!database.show.allow) return database.show.reason ?? "";
  if (!database.read.allow) return database.read.reason ?? "";
  if (database.names.error) return database.names.error;
  if (database.availability !== "online") return database.read.reason ?? "";
  const markKind = database.names.mark?.kind;
  if (markKind === "stale" || markKind === "partial" || markKind === "inconsistent") {
    // The counts stay: they say when this login sees only part of the database.
    return [...(database.names.mark.reasons ?? []), database.counts].filter(Boolean).join(" ");
  }
  return database.counts;
}

/**
 * Widths of the name column, in characters, for each kind of row. Each kind
 * sizes to its longest name so the columns after it line up. Longer names are
 * cut at the cap; the status line and the tooltip show them in full. Names are counted as displayed, with escapes.
 */
const NAME_CAP = 24;

export function nameColumnWidths(rows: Row[]): Record<string, string> {
  const longest = { conn: 8, db: 8, obj: 8 };
  for (const row of rows) {
    if (row.kind === "conn") longest.conn = Math.max(longest.conn, vis(row.c.profile.label).length + 4);
    else if (row.kind === "db") longest.db = Math.max(longest.db, vis(row.d.name).length);
    else if (row.kind === "obj") longest.obj = Math.max(longest.obj, vis(row.o.object.name).length);
  }
  const width = (n: number) => String(Math.min(n, NAME_CAP) + 1);
  return {
    "--name-conn": width(longest.conn),
    "--name-db": width(longest.db),
    "--name-obj": width(longest.obj),
  };
}

/** The selected row in words, in full, for the status line. */
export function selectedRowText(appState: State): string | null {
  if (!appState.selected) return null;
  const selectedRow = flatten(appState).find((row) => row.node === appState.selected);
  return selectedRow ? describeRow(selectedRow) : null;
}

export function describeRow(row: Row): string {
  const word = (w: { glyph: string; word: string }) => `${w.glyph}${w.word}`;
  const join = (...parts: (string | undefined | false)[]) => parts.filter(Boolean).join(" · ");
  switch (row.kind) {
    case "conn": {
      const connection = row.c;
      return join(
        vis(connection.profile.label),
        connection.profile.tlsPolicy === "trust-unverified" && word(unverifiedTLSWord),
        word(connectionWord(connection, connectionsUnconfirmed())),
        vis(`${connection.profile.host}:${connection.profile.port}`),
        vis(connection.server?.principal || connection.profile.user),
        connection.message && vis(connection.message),
      );
    }
    case "db": {
      const database = row.d;
      const unconfirmed = isUnconfirmed(row.view);
      const state =
        database.identity !== "matching"
          ? word(identityWord[database.identity])
          : database.availability !== "online"
            ? word(availabilityWord[database.availability]) +
              (database.engineState ? " " + vis(database.engineState) : "")
            : word(unitLabel(database.names.state, database.names.mark, unconfirmed));
      const readReasons =
        database.names.mark?.kind === "read" ? (database.names.mark.reasons ?? []).join(" ") : "";
      return join(
        vis(database.name),
        database.environment ? database.environment.toUpperCase() : "UNSET (treated as live)",
        state,
        vis(dbNote(database)),
        vis(readReasons),
        unconfirmed && unconfirmedReason,
      );
    }
    case "schema":
      return join(vis(schemaTitle(row.name)), counted(row.count, "object"));
    case "obj": {
      const objectRow = row.o;
      const unconfirmed = isUnconfirmed(row.view);
      return join(
        vis(qualifiedName(objectRow.object.schema, objectRow.object.name)),
        vis(classWord[objectRow.object.key.class] ?? objectRow.object.key.class),
        word(unitLabel(objectRow.state, objectRow.mark, unconfirmed)),
        vis(rowReasons(objectRow)),
        unconfirmed && objectRow.state !== "not-loaded" && unconfirmedReason,
      );
    }
    case "info":
      return vis(row.text);
    case "notread":
      return (
        "not read in this version: " +
        row.items
          .map(
            (k) =>
              `${k.count >= 0 ? k.count : "uncounted"} ${vis(k.kind)}${k.note ? ` (${vis(k.note)})` : ""}`,
          )
          .join(", ")
      );
  }
}

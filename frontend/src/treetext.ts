// An explorer row in words, in full: for its tooltip and for assistive
// technology, because the row itself cuts long names and keeps reasons out.
import { connectionState, databaseState, type ItemState } from "./states";
import { qualifiedName, vis } from "./text";
import { objectRowState, type Row } from "./treerows";
import { classWord, counted, environmentWord } from "./words";

export function describeRow(row: Row): string {
  const about = (...parts: Array<string | undefined>) =>
    parts
      .filter((part) => !!part)
      .map((part) => vis(part))
      .join(", ");
  const state = (item: ItemState | undefined) => item && `${item.word}${item.why ? `: ${item.why}` : ""}`;
  switch (row.kind) {
    case "conn": {
      const { profile } = row.connection;
      return about(
        profile.label,
        `${profile.host}:${profile.port}`,
        environmentWord(profile.environment ?? ""),
        state(connectionState(row.connection)) ?? "connected",
      );
    }
    case "db":
      return about(
        row.database.name,
        environmentWord(row.database.environment),
        row.database.counts,
        state(databaseState(row.connection, row.database)),
      );
    case "schema":
    case "kind":
      return about(row.title, counted(row.objects.length, "object"));
    case "obj": {
      const { object } = row.object;
      return about(
        qualifiedName(object.schema, object.name),
        classWord[object.key.class] ?? object.key.class,
        row.isHistory ? "read from the database seen before" : undefined,
        state(objectRowState(row)),
      );
    }
    case "note":
      return vis(row.text);
  }
}

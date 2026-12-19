// What a change form holds while the user fills it in, and the change it
// stands for. The program checks every value and writes the SQL; the window
// only gathers what was typed and chosen.
import type { Change, ChangeKind, ObjectKey, TableColumn } from "./types";

export interface DraftColumn {
  existingIdentity?: boolean;
  name: string;
  type: string;
  nullable: boolean;
  default: string;
  identity: boolean;
  seed: string;
  increment: string;
}

export interface ChangeDraft {
  kind: ChangeKind;
  /** The schema of a new table. */
  schema: string;
  /** The name of what is made or deleted: a table, a key, a check or an index. Empty lets the program name it. */
  name: string;
  /** A new name, for a rename. */
  newName: string;
  /** The column that is changed, renamed or deleted, by its name now. */
  column: string;
  /** The columns of a new table, or the one column that is added or changed. */
  columns: DraftColumn[];
  /** The primary key of a new table. */
  primaryKey: DraftColumn[];
  /** The columns of a key or an index, in the order they were chosen. */
  keyColumns: string[];
  descending: string[];
  include: string[];
  unique: boolean;
  filter: string;
  expression: string;
  refSchema: string;
  refTable: string;
  /** The columns pointed at, one for each of keyColumns. */
  refColumns: string[];
  onDelete: string;
  onUpdate: string;
}

export const emptyColumn = (): DraftColumn => ({
  name: "",
  type: "",
  nullable: true,
  default: "",
  identity: false,
  seed: "1",
  increment: "1",
});

export function newDraft(kind: ChangeKind, values: Partial<ChangeDraft> = {}): ChangeDraft {
  return {
    kind,
    schema: "",
    name: "",
    newName: "",
    column: "",
    columns: kind === "create-table" ? [emptyColumn()] : [emptyColumn()],
    primaryKey: [],
    keyColumns: [],
    descending: [],
    include: [],
    unique: false,
    filter: "",
    expression: "",
    refSchema: "",
    refTable: "",
    refColumns: [],
    onDelete: "",
    onUpdate: "",
    ...values,
  };
}

const identityOf = (column: DraftColumn) =>
  column.identity ? { seed: column.seed.trim(), increment: column.increment.trim() } : undefined;

function newColumn(column: DraftColumn): TableColumn {
  return {
    name: column.name.trim(),
    type: column.type.trim(),
    nullable: column.nullable,
    default: column.default.trim(),
    identity: identityOf(column),
  };
}

/** The change a draft stands for, as the program takes it. */
export function changeOf(draft: ChangeDraft, table: ObjectKey | undefined): Change {
  const change: Change = { kind: draft.kind, table };
  const first = draft.columns[0] ?? emptyColumn();
  const name = draft.name.trim();
  switch (draft.kind) {
    case "create-table":
      return {
        kind: draft.kind,
        createTable: {
          schema: draft.schema.trim(),
          name,
          columns: draft.columns.map(newColumn),
          primaryKey: draft.primaryKey.map((column) => column.name.trim()),
          primaryKeyName: "",
        },
      };
    case "rename-table":
      return { ...change, renameTable: { newName: draft.newName.trim() } };
    case "drop-table":
      return change;
    case "add-column":
      return { ...change, addColumn: newColumn(first) };
    case "alter-column":
      return {
        ...change,
        alterColumn: {
          column: draft.column,
          type: first.type.trim(),
          nullable: first.nullable,
          default: first.default.trim(),
          addIdentity: identityOf(first),
        },
      };
    case "rename-column":
      return { ...change, renameColumn: { column: draft.column, newName: draft.newName.trim() } };
    case "drop-column":
      return { ...change, dropColumn: { name: draft.column } };
    case "add-primary-key":
    case "add-unique":
      return { ...change, addKey: { name, columns: draft.keyColumns } };
    case "add-foreign-key":
      return {
        ...change,
        addForeignKey: {
          name,
          columns: draft.keyColumns,
          refSchema: draft.refSchema.trim(),
          refTable: draft.refTable.trim(),
          refColumns: draft.keyColumns.map((_, i) => (draft.refColumns[i] ?? "").trim()),
          onDelete: draft.onDelete,
          onUpdate: draft.onUpdate,
        },
      };
    case "add-check":
      return { ...change, addCheck: { name, expression: draft.expression.trim() } };
    case "create-index":
      return {
        ...change,
        createIndex: {
          name,
          columns: draft.keyColumns.map((column) => ({
            name: column,
            descending: draft.descending.includes(column),
          })),
          unique: draft.unique,
          include: draft.include,
          filter: draft.filter.trim(),
        },
      };
    case "drop-primary-key":
    case "drop-unique":
    case "drop-foreign-key":
    case "drop-check":
    case "drop-index":
      return { ...change, drop: { name } };
  }
}

/** Changes that need nothing typed: the plan is written as soon as the tab opens. */
export const needsNoInput = (kind: ChangeKind) => kind.startsWith("drop-");

/** Adds a name to a list of chosen ones, or takes it out, keeping the order of choosing. */
export const toggled = (list: string[], name: string, on: boolean) =>
  on ? [...list.filter((one) => one !== name), name] : list.filter((one) => one !== name);

// Pieces of SQL that menus copy, made of names the window holds. Every name is
// in brackets: whether a bare one would be a reserved word is not known here.
import type { Column, Edge } from "./types";

export const bracketed = (name: string) => "[" + name.replaceAll("]", "]]") + "]";

const fullName = (...parts: Array<string | undefined>) =>
  parts
    .filter((part) => part !== undefined)
    .map(bracketed)
    .join(".");

/** A table as a query names it. Without a database it is the one that the query runs in. */
export const tableName = (database: string | undefined, schema: string | undefined, name: string) =>
  fullName(database, schema || undefined, name);

export const selectList = (columns: Column[]) => columns.map((column) => bracketed(column.name)).join(", ");

export const selectStatement = (table: string, columns: Column[]) =>
  `SELECT ${columns.length ? selectList(columns) : "*"}\nFROM ${table};`;

/** The condition that joins both tables of a key. Undefined while a part of it is not known. */
export function joinCondition({ from, to }: Edge): string | undefined {
  const [here, there] = [from.columns ?? [], to.columns ?? []];
  const isKnown = from.name && to.name && here.length > 0 && here.length === there.length;
  if (!isKnown || [...here, ...there].includes("")) return undefined;
  const [one, other] = [
    fullName(from.schema || undefined, from.name),
    fullName(to.schema || undefined, to.name),
  ];
  return here
    .map((column, i) => `${one}.${bracketed(column)} = ${other}.${bracketed(there[i])}`)
    .join(" AND ");
}

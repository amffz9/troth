// Pieces of SQL that menus copy, made of names the window holds. Every name is
// in brackets: whether a bare one would be a reserved word is not known here.
import type { Column, Edge } from "./types";

export const bracketed = (name: string) => "[" + name.replaceAll("]", "]]") + "]";

export function identifier(name: string, engine = "sqlserver") {
  if (engine === "sqlserver") return bracketed(name);
  const delimiter = engine === "mysql" ? "`" : '"';
  return delimiter + name.replaceAll(delimiter, delimiter + delimiter) + delimiter;
}

const fullName = (engine: string | undefined, ...parts: Array<string | undefined>) =>
  parts
    .filter((part) => part !== undefined)
    .map((part) => identifier(part, engine))
    .join(".");

/** A table as a query names it. Without a database it is the one that the query runs in. */
export const tableName = (
  database: string | undefined,
  schema: string | undefined,
  name: string,
  engine = "sqlserver",
) =>
  fullName(
    engine,
    engine === "sqlserver" ? database : undefined,
    schema || (engine === "mysql" ? database : undefined),
    name,
  );

export const selectList = (columns: Column[], engine?: string) =>
  columns.map((column) => identifier(column.name, engine)).join(", ");

export const selectStatement = (table: string, columns: Column[], engine?: string) =>
  `SELECT ${columns.length ? selectList(columns, engine) : "*"}\nFROM ${table};`;

/** The condition that joins both tables of a key. Undefined while a part of it is not known. */
export function joinCondition({ from, to }: Edge, engine?: string): string | undefined {
  const [here, there] = [from.columns ?? [], to.columns ?? []];
  const isKnown = from.name && to.name && here.length > 0 && here.length === there.length;
  if (!isKnown || [...here, ...there].includes("")) return undefined;
  const [one, other] = [
    fullName(engine, from.schema || undefined, from.name),
    fullName(engine, to.schema || undefined, to.name),
  ];
  return here
    .map((column, i) => `${one}.${identifier(column, engine)} = ${other}.${identifier(there[i], engine)}`)
    .join(" AND ");
}

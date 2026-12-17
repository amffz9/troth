// Pieces of SQL that menus copy, made of names the window holds. Every name is
// in brackets: whether a bare one would be a reserved word is not known here.
import type { Column, Edge } from "./types";

export const bracketed = (name: string) => "[" + name.replaceAll("]", "]]") + "]";

const fullName = (schema: string | undefined, name: string | undefined) =>
  (schema ? bracketed(schema) + "." : "") + bracketed(name ?? "");

export const selectList = (columns: Column[]) => columns.map((column) => bracketed(column.name)).join(", ");

export const selectStatement = (schema: string, name: string, columns: Column[]) =>
  `SELECT ${selectList(columns)}\nFROM ${fullName(schema, name)};`;

/** The condition that joins both tables of a key. Undefined while a part of it is not known. */
export function joinCondition({ from, to }: Edge): string | undefined {
  const [here, there] = [from.columns ?? [], to.columns ?? []];
  const isKnown = from.name && to.name && here.length > 0 && here.length === there.length;
  if (!isKnown || [...here, ...there].includes("")) return undefined;
  const [one, other] = [fullName(from.schema, from.name), fullName(to.schema, to.name)];
  return here
    .map((column, i) => `${one}.${bracketed(column)} = ${other}.${bracketed(there[i])}`)
    .join(" AND ");
}

// Map keys and ids of explorer rows. They are JSON arrays, so a name holding
// any character (a dot, a bracket, a newline) can never make two different
// places collide.
import type { ObjectKey } from "./types";

export const dbKey = (profileId: string, db: string) => JSON.stringify([profileId, db]);
export const keyId = (key: ObjectKey) =>
  JSON.stringify([
    key.db,
    key.class,
    key.id ?? "",
    key.namespace ?? "",
    key.name ?? "",
    key.signature ?? "",
    key.parent ?? "",
    key.created ?? "",
  ]);

export const connNode = (profileId: string) => JSON.stringify(["connection", profileId]);
export const dbNode = (profileId: string, db: string) => JSON.stringify(["database", profileId, db]);
export const schemaNode = (profileId: string, db: string, schema: string) =>
  JSON.stringify(["schema", profileId, db, schema]);
/** One kind of object in a schema, such as its tables. */
export const kindNode = (profileId: string, db: string, schema: string, objectClass: string) =>
  JSON.stringify(["kind", profileId, db, schema, objectClass]);
/** A line under a database that is not an object, such as a refusal. */
export const infoNode = (profileId: string, db: string, what: string) =>
  JSON.stringify(["info", profileId, db, what]);
export const objNode = (profileId: string, key: ObjectKey) =>
  JSON.stringify(["object", profileId, key.db, keyId(key)]);

/** What an id stands for: what, the connection, and the database if it is in one. */
export function nodeParts(node: string): { what: string; profile: string; db?: string; rest: string[] } {
  const [what, profile, db, ...rest] = JSON.parse(node) as string[];
  return { what, profile, db, rest };
}

export function keyFromId(id: string): ObjectKey {
  const [db, objectClass, objectId, namespace, name, signature, parent, created] = JSON.parse(id) as string[];
  const key: ObjectKey = { db, class: objectClass };
  if (objectId) key.id = objectId;
  if (namespace) key.namespace = namespace;
  if (name) key.name = name;
  if (signature) key.signature = signature;
  if (parent) key.parent = parent;
  if (created) key.created = created;
  return key;
}

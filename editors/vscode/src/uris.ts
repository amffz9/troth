// troth: URIs. Definition returns troth://object/<profile>/<database>/<schema>/<name>
// with every segment percent-encoded; the schema may be empty.

export interface ObjectRef {
  profile: string;
  database: string;
  schema: string;
  name: string;
}

export const TROTH_SCHEME = 'troth';

/** The wire form of an object reference, as the server writes it. */
export function objectUri(o: ObjectRef): string {
  const seg = (s: string) => encodeURIComponent(s).replace(/[!'()*]/g, (c) => '%' + c.charCodeAt(0).toString(16).toUpperCase());
  return `troth://object/${seg(o.profile)}/${seg(o.database)}/${seg(o.schema)}/${seg(o.name)}`;
}

const WIRE_PREFIX = 'troth://object/';

/** True for a string that has the exact shape the server writes: four percent-encoded segments. */
export function isWireUri(value: string): boolean {
  if (!value.startsWith(WIRE_PREFIX)) return false;
  const segs = value.slice(WIRE_PREFIX.length).split('/');
  if (segs.length !== 4) return false;
  return segs.every((s, i) => (s !== '' || i === 2) && !/[?#]/.test(s));
}

function decodeLoose(s: string): string {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}

/**
 * How a troth: address from the server becomes a VS Code Uri. Troth's database
 * ids can contain "/" (percent-encoded on the wire), which VS Code would decode
 * and lose, so the exact wire string rides in the query and the path only
 * serves for the tab title.
 */
export function partsFromWire(value: string): { scheme: string; authority: string; path: string; query: string } | undefined {
  if (!isWireUri(value)) return undefined;
  const segs = value.slice(WIRE_PREFIX.length).split('/').map(decodeLoose);
  return { scheme: TROTH_SCHEME, authority: 'object', path: '/' + segs.map((x) => x.replace(/\//g, '|')).join('/'), query: value };
}

/** The wire form to send back to the server for a troth: Uri; undefined when it is not one of ours. */
export function wireUriFrom(parts: { scheme: string; authority: string; path: string; query?: string }): string | undefined {
  if (parts.scheme !== TROTH_SCHEME || parts.authority !== 'object') return undefined;
  if (parts.query && isWireUri(parts.query)) return parts.query;
  return undefined;
}

/** A short title for the editor tab: schema.name. */
export function objectTitle(parts: { path: string }): string {
  const segs = parts.path.slice(1).split('/');
  const name = segs[segs.length - 1] ?? '';
  const schema = segs[segs.length - 2] ?? '';
  return schema !== '' ? `${schema}.${name}` : name;
}

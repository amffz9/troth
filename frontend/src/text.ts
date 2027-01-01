// Database text is shown as text only. Control, invisible and direction-changing
// characters are replaced by visible escapes such as \u202E, so a name can never
// reorder, hide or break the text around it.

// Code points are written as numbers so no editor or tool can turn them into
// the characters themselves.
const RANGES: Array<[number, number]> = [
  [0x0000, 0x001f], // C0 controls
  [0x007f, 0x009f], // DEL and C1 controls
  [0x00ad, 0x00ad], // soft hyphen
  [0x034f, 0x034f], // combining grapheme joiner
  [0x061c, 0x061c], // Arabic letter mark
  [0x115f, 0x1160], // Hangul fillers
  [0x17b4, 0x17b5],
  [0x180b, 0x180f], // Mongolian variation selectors and vowel separator
  [0x200b, 0x200f], // zero-width space, joiners, LRM, RLM
  [0x2028, 0x202e], // line and paragraph separators, embeddings and overrides
  [0x2060, 0x206f], // word joiner, invisible operators, isolates
  [0x3164, 0x3164],
  [0xfe00, 0xfe0f], // variation selectors
  [0xfeff, 0xfeff], // byte order mark
  [0xffa0, 0xffa0],
  [0xfff0, 0xfffb], // interlinear annotations
  [0xe0000, 0xe007f], // tag characters
];

/**
 * The same characters as an expression, for the editor of queries. The first
 * range is left out: the editor shows control characters by itself, and a tab
 * is layout there.
 */
export const invisibleCharacters = new RegExp(
  `[${RANGES.slice(1)
    .map((range) => range.map((cp) => `\\u{${cp.toString(16)}}`).join("-"))
    .join("")}]`,
  "u",
);

function isSpecial(cp: number): boolean {
  for (const [lo, hi] of RANGES) {
    if (cp >= lo && cp <= hi) return true;
  }
  return cp >= 0xd800 && cp <= 0xdfff; // lone surrogate
}

const TAB = 0x09;
const LF = 0x0a;
const CR = 0x0d;

function escapeCode(cp: number): string {
  const hex = cp.toString(16).toUpperCase();
  return cp > 0xffff ? "\\u{" + hex + "}" : "\\u" + hex.padStart(4, "0");
}

export interface Segment {
  text: string;
  esc: boolean;
}

/**
 * Splits s into plain runs and escapes. In multiline mode (definitions), tab,
 * line feed and CR LF stay as layout; every other special character is escaped.
 */
export function segments(input: string | null | undefined, multiline = false): Segment[] {
  const out: Segment[] = [];
  if (!input) return out;
  let plain = "";
  const push = (text: string, esc: boolean) => {
    if (!esc) {
      plain += text;
      return;
    }
    if (plain) {
      out.push({ text: plain, esc: false });
      plain = "";
    }
    out.push({ text, esc: true });
  };
  for (let i = 0; i < input.length;) {
    const codePoint = input.codePointAt(i)!;
    const width = codePoint > 0xffff ? 2 : 1;
    if (multiline && (codePoint === TAB || codePoint === LF)) {
      push(String.fromCodePoint(codePoint), false);
    } else if (multiline && codePoint === CR && input.codePointAt(i + 1) === LF) {
      // CR LF is an ordinary line break in SQL Server definitions.
    } else if (isSpecial(codePoint)) {
      push(escapeCode(codePoint), true);
    } else {
      push(input.slice(i, i + width), false);
    }
    i += width;
  }
  if (plain) out.push({ text: plain, esc: false });
  return out;
}

/** The visible form as one string, for titles and tooltips. */
export function vis(s: string | null | undefined, multiline = false): string {
  return segments(s, multiline)
    .map((x) => x.text)
    .join("");
}

/** True when s holds a character that is shown escaped. */
export function hasSpecial(s: string, multiline = false): boolean {
  return segments(s, multiline).some((x) => x.esc);
}

// ---- names in running text ---------------------------------------------------
// A name on its own is shown as it is. In a list or before and after a dot it
// is put in brackets unless it is a plain identifier, as SQL Server writes it:
// the two columns "a, b" and "c" must not look like three.

const PLAIN_IDENTIFIER = /^[\p{L}_@#][\p{L}\p{N}_@#$]*$/u;

export function quoteName(name: string): string {
  return PLAIN_IDENTIFIER.test(name) ? name : "[" + name.replaceAll("]", "]]") + "]";
}

/** "schema.name" as read, or the name alone where the engine has no schemas. */
export const dottedName = ({ schema, name }: { schema: string; name: string }) =>
  schema ? `${schema}.${name}` : name;

/**
 * A routine's identity arguments in parentheses, from its key. Overloads share
 * their name, so these follow it wherever it is shown; text written into SQL
 * uses the name alone.
 */
export function argumentsOf(key: { class: string; signature?: string }): string {
  return key.signature && (key.class === "function" || key.class === "procedure") ? `(${key.signature})` : "";
}

/** "schema.name", or the name alone for an object without a schema. */
export function qualifiedName(schema: string | undefined, name: string | undefined): string {
  return (schema ? quoteName(schema) + "." : "") + quoteName(name ?? "");
}

/** Column names as a list. A name the server did not return shows as "?". */
export function joinNames(names: string[] | null | undefined): string {
  return (names ?? []).map((name) => (name === "" ? "?" : quoteName(name))).join(", ");
}

// ---- times -------------------------------------------------------------------

export function hhmm(iso: string | null | undefined): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (isNaN(d.getTime())) return "";
  return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
}

export function hhmmss(iso: string | null | undefined): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (isNaN(d.getTime())) return "";
  return d.toLocaleTimeString([], {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hourCycle: "h23",
  });
}

export function dateTime(iso: string | null | undefined): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (isNaN(date.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

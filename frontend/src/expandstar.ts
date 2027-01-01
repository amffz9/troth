// Writes a * of a SELECT list out as the names of the columns it stands for.
// The program knows the columns (internal/complete); this module finds the *
// that is meant, and puts the names in its place.
import { say } from "./messages";
import { replaceInText } from "./sqleditor";
import type { QueryTab } from "./store";
import { completionAt } from "./suggestions";

/** As many as are asked about, so that a line full of them costs little. */
const MOST_TRIED = 4;

/** The place right after each * of the cursor's line, the nearest to the cursor first. */
export function starsNear(text: string, cursor: number): number[] {
  const lineStart = text.lastIndexOf("\n", cursor - 1) + 1;
  const nextBreak = text.indexOf("\n", cursor);
  const lineEnd = nextBreak < 0 ? text.length : nextBreak;
  const places: number[] = [];
  for (let at = lineStart; at < lineEnd; at++) if (text[at] === "*") places.push(at + 1);
  const distance = (after: number) => Math.min(Math.abs(cursor - after), Math.abs(cursor - (after - 1)));
  return places.sort((one, other) => distance(one) - distance(other));
}

/** Replaces the * at the cursor, or else the nearest one of its line, by column names. */
export async function expandStar(tab: QueryTab) {
  const before = tab.editor;
  const text = before.doc.toString();
  const reasons: string[] = [];
  for (const after of starsNear(text, before.selection.main.head).slice(0, MOST_TRIED)) {
    const answer = await completionAt(tab, text, after);
    // Only a * that stands for columns is itself what a suggestion replaces.
    if (!answer || answer.to !== after || answer.from === after) continue;
    const list = answer.items?.find((item) => item.kind === "columns");
    if (!list) {
      reasons.push(...(answer.notes ?? []));
      continue;
    }
    if (!replaceInText(tab, before, answer.from, answer.to, list.insert))
      say("The text changed. It was left alone.", { tone: "warn", about: "expand" });
    return;
  }
  const why = reasons.length
    ? reasons.join(" ")
    : "Put the cursor on the line of a * that stands for columns.";
  say(`No * was written out. ${why}`, { about: "expand" });
}

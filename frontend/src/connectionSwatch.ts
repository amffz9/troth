// The colours a connection can have, and the colour and glyph suggested for a
// new one. The core refuses a pair another connection has, so a first
// connection must not fail on a field the user had no reason to touch.
import type { ConnectionView } from "./types";

/** Each has a class c-<name> in styles/controls.css. */
export const colourNames = [
  "teal",
  "red",
  "green",
  "amber",
  "blue",
  "grey",
  "purple",
  "olive",
  "orange",
  "pink",
  "brown",
  "cyan",
];

/** Red is the sign of a live database, so it is offered only to a connection that has it already. */
export const offeredColours = (current = "") =>
  colourNames.filter((name) => name !== "red" || current === "red");

export interface Swatch {
  colour: string;
  glyph: string;
}

/** A pair no connection uses: the label's first letter, in a colour of its own if one is left. */
export function freeSwatch(label: string, conns: ConnectionView[]): Swatch {
  const glyph = /[\p{L}\p{N}]/u.exec(label)?.[0].toUpperCase() ?? "N"; // N for new
  const coloursUsed = new Set(conns.map((connection) => connection.profile.colour));
  const unusedColour = offeredColours().find((colour) => !coloursUsed.has(colour));
  if (unusedColour) return { colour: unusedColour, glyph };

  const pairsUsed = new Set(conns.map(({ profile }) => `${profile.colour} ${profile.glyph}`));
  for (const suffix of ["", "1", "2", "3", "4", "5", "6", "7", "8", "9"]) {
    const colour = offeredColours().find((name) => !pairsUsed.has(`${name} ${glyph}${suffix}`));
    if (colour) return { colour, glyph: glyph + suffix };
  }
  return { colour: offeredColours()[0], glyph }; // the core says it is taken
}

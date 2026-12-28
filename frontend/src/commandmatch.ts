// Which actions a typed text means, and in what order (the command palette).
// Kept apart from the actions themselves, so it can be tested without a window.

export interface Named {
  label: string;
  /** The thing it is about, with its place. Actions with the same one stand together. */
  where: string;
}

/** How well a text fits an action. A smaller number fits better. */
type Fit = number;
const Fit = {
  /** The name begins with what was typed. */
  Begins: 0,
  /** Every word begins a word of the name. */
  WordStarts: 1,
  /** Every word occurs in the name. */
  InName: 2,
  /** Every word occurs in the name or in what the action is about. */
  InNameOrPlace: 3,
  /** The letters are the first letters of the name's words: "nq" for New query. */
  Initials: 4,
  None: 5,
};

/**
 * The actions that the typed text fits. They keep their order while nothing
 * is typed. Otherwise the things they are about are ordered by their action
 * that fits best, and the actions of each thing likewise; things that fit
 * equally well keep their order, so what has the focus still comes first.
 */
export function matching<T extends Named>(all: T[], query: string): T[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return all;
  const fits = new Map<T, Fit>();
  const bestOf = new Map<string, Fit>();
  const placeOf = new Map<string, number>(); // where each thing first stands in the list
  all.forEach((one, i) => {
    if (!placeOf.has(one.where)) placeOf.set(one.where, i);
    const fit = fitOf(one, words);
    if (fit === Fit.None) return;
    fits.set(one, fit);
    bestOf.set(one.where, Math.min(fit, bestOf.get(one.where) ?? Fit.None));
  });
  // Array.sort is stable: what is equal keeps the order it was given in.
  return [...fits.keys()].sort(
    (a, b) =>
      bestOf.get(a.where)! - bestOf.get(b.where)! ||
      placeOf.get(a.where)! - placeOf.get(b.where)! || // the actions of one thing stay together
      fits.get(a)! - fits.get(b)!,
  );
}

function fitOf({ label, where }: Named, words: string[]): Fit {
  const name = label.toLowerCase();
  const nameWords = name.split(/[^\p{L}\p{N}]+/u).filter(Boolean);
  if (name.startsWith(words.join(" "))) return Fit.Begins;
  if (words.every((word) => nameWords.some((part) => part.startsWith(word)))) return Fit.WordStarts;
  if (words.every((word) => name.includes(word))) return Fit.InName;
  const text = `${name} ${where.toLowerCase()}`;
  if (words.every((word) => text.includes(word))) return Fit.InNameOrPlace;
  const initials = nameWords.map((part) => part[0]).join("");
  if (words.length === 1 && words[0].length > 1 && initials.startsWith(words[0])) return Fit.Initials;
  return Fit.None;
}

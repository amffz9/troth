// What the editor draws over a text: the colours of SQL, and the places where
// the last run found an error.
import { type Range, RangeSetBuilder, StateEffect, StateField } from "@codemirror/state";
import { Decoration, type DecorationSet, EditorView, ViewPlugin, type ViewUpdate } from "@codemirror/view";
import { sqlTokens, type SqlKind, type SqlToken } from "./sqltext";
import { vis } from "./text";

// ---- colours ----------------------------------------------------------------------

/** A longer text stays black, so that typing in it does not wait for its colours. */
const LONGEST_COLOURED = 1_000_000;

const colourOf = Object.fromEntries(
  (["keyword", "string", "number", "comment"] as const).map((kind) => [
    kind,
    Decoration.mark({ class: `sql-${kind}` }),
  ]),
) as Record<Exclude<SqlKind, "">, Decoration>;

export const sqlColours = ViewPlugin.fromClass(
  class {
    tokens: SqlToken[] = [];
    decorations: DecorationSet;

    constructor(view: EditorView) {
      this.read(view);
      this.decorations = this.inSight(view);
    }

    update(update: ViewUpdate) {
      if (update.docChanged) this.read(update.view);
      if (update.docChanged || update.viewportChanged) this.decorations = this.inSight(update.view);
    }

    read({ state }: EditorView) {
      this.tokens = state.doc.length > LONGEST_COLOURED ? [] : sqlTokens(state.doc.toString());
    }

    inSight(view: EditorView): DecorationSet {
      const set = new RangeSetBuilder<Decoration>();
      for (const { from, to } of view.visibleRanges) {
        for (let i = firstEndingAfter(this.tokens, from); this.tokens[i]?.from < to; i++) {
          const token = this.tokens[i];
          set.add(token.from, token.from + token.text.length, colourOf[token.kind as Exclude<SqlKind, "">]);
        }
      }
      return set.finish();
    }
  },
  { decorations: (plugin) => plugin.decorations },
);

/** Tokens stand in their order, so half of them can be left out at each look. */
function firstEndingAfter(tokens: SqlToken[], place: number): number {
  let [low, high] = [0, tokens.length];
  while (low < high) {
    const middle = (low + high) >> 1;
    if (tokens[middle].from + tokens[middle].text.length <= place) low = middle + 1;
    else high = middle;
  }
  return low;
}

// ---- errors -----------------------------------------------------------------------

export interface ErrorMark {
  from: number;
  to: number;
  text: string;
}

/** Replaces the errors that are marked. */
export const showErrors = StateEffect.define<ErrorMark[]>();

export const errorMarks = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(marks, transaction) {
    for (const effect of transaction.effects)
      if (effect.is(showErrors))
        return Decoration.set(underlined(effect.value, transaction.newDoc.length), true);
    return transaction.docChanged ? Decoration.none : marks;
  },
  provide: (field) => EditorView.decorations.from(field),
});

const underlined = (errors: ErrorMark[], length: number): Array<Range<Decoration>> =>
  errors
    .filter(({ from, to }) => from < to && to <= length)
    .map(({ from, to, text }) =>
      Decoration.mark({ class: "sql-error", attributes: { title: vis(text) } }).range(from, to),
    );

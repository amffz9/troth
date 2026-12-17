// Suggestions while a query is written. The program works them out from the
// structure it holds (internal/complete) and gives them in the order they are
// shown in; this module decides only when to ask, and draws the answer.
import type { Completion as Option, CompletionContext, CompletionResult } from "@codemirror/autocomplete";
import { type ComponentChild, render } from "preact";
import { invokeHeld } from "./bridge";
import { Icon, type IconName } from "./icons";
import { say } from "./messages";
import { knownToProgram } from "./queryActions";
import { type QueryTab, state } from "./store";
import { vis } from "./text";
import type { Completion, Suggestion, SuggestionKind } from "./types";

export interface SuggestionOption extends Option {
  item: Suggestion;
  /** More has to follow, as after a schema. */
  again: boolean;
}

/** What can stand at a place of a text. Undefined when there is no answer. */
export async function completionAt(tab: QueryTab, text: string, at: number): Promise<Completion | undefined> {
  const query = await knownToProgram(tab);
  if (query === undefined) return undefined;
  const wanted = { text, at, fullNames: state.settings.fullNames };
  return (await invokeHeld<Completion>("completeQuery", { query, wanted })).value;
}

/** After these a name goes on or begins. */
const CALLS_FOR_NAME = /[\p{L}\p{N}_@#$["."]/u;

/** After a space the list opens by itself only where little else can follow: a table, or how to join it. */
const OPENS_AFTER_SPACE = new Set<SuggestionKind>(["table", "view", "join", "with", "schema"]);

export async function suggest(tab: QueryTab, context: CompletionContext): Promise<CompletionResult | null> {
  const { state: editor, pos, explicit } = context;
  const before = editor.sliceDoc(pos - 1, pos);
  if (!explicit && before !== " " && !CALLS_FOR_NAME.test(before)) return null;

  const answer = await completionAt(tab, editor.doc.toString(), pos);
  if (!answer || context.aborted) return null;
  const items = answer.items ?? [];
  if (!items.length) {
    if (explicit) sayWhyNothing(answer);
    return null;
  }
  if (!explicit && before === " " && !OPENS_AFTER_SPACE.has(items[0].kind)) return null;
  const written = editor.sliceDoc(answer.from, answer.to);
  if (!explicit && isAlreadyWritten(items[0], written)) return null;

  return {
    from: answer.from,
    to: answer.to,
    filter: false, // the program has chosen and ordered them
    options: items.map((item) => optionOf(item, answer)),
    getMatch: (option) => matchedPart(option.label, written),
  };
}

/** So that Enter after a name that is complete begins a new line. */
const isAlreadyWritten = (first: Suggestion, written: string) =>
  !first.again && first.insert.toLowerCase() === written.toLowerCase();

function sayWhyNothing({ expected, notes }: Completion) {
  const known = notes?.length ? notes.join(" ") : expected && `Expected here: ${expected}.`;
  say(["Nothing to suggest here.", known].filter(Boolean).join(" "), { about: "suggestions" });
}

/** Where the written letters stand in a label, as a pair of places. */
function matchedPart(label: string, written: string): number[] {
  const letters = written.replace(/^[["]|[\]"]$/g, "").toLowerCase();
  const at = letters ? label.toLowerCase().indexOf(letters) : -1;
  return at < 0 ? [] : [at, at + letters.length];
}

function optionOf(item: Suggestion, answer: Completion): SuggestionOption {
  const notes = [
    ...(answer.notes ?? []),
    ...(answer.more ? [`${answer.more} more. Type to find them.`] : []),
  ];
  return {
    item,
    again: item.again,
    label: vis(item.label),
    apply: item.insert,
    // The panel beside the list is only for what the row itself does not say.
    info: item.facts?.length ? () => drawn(<About item={item} />, "div") : undefined,
    // One group for all of them, whose heading says what is missing from the list.
    section: notes.length
      ? { name: "notes", header: () => drawn(vis(notes.join(" ")), "li", "suggestion-notes") }
      : undefined,
  };
}

// ---- how one looks ------------------------------------------------------------------

const signs: Record<SuggestionKind, IconName | undefined> = {
  column: undefined,
  columns: "table",
  table: "table",
  view: "view",
  synonym: "synonym",
  function: "function",
  procedure: "procedure",
  with: "table",
  alias: undefined,
  schema: "schema",
  database: "database",
  join: "to",
  keyword: undefined,
  type: undefined,
};

/** What stands before and after the label, which CodeMirror draws at position 50. */
export const suggestionParts = [
  {
    position: 20,
    render: (option: Option) => {
      const sign = signs[(option as SuggestionOption).item.kind];
      return drawn(sign && <Icon name={sign} />, "span", "suggestion-sign");
    },
  },
  {
    position: 80,
    render: (option: Option) => drawn(vis((option as SuggestionOption).item.type), "span", "suggestion-type"),
  },
  {
    position: 90,
    render: (option: Option) =>
      drawn(vis((option as SuggestionOption).item.source), "span", "suggestion-source"),
  },
];

function About(props: { item: Suggestion }) {
  const { label, type, source, facts } = props.item;
  return (
    <>
      <p>
        <b>{vis(label)}</b> {vis(type)}
      </p>
      {source && <p class="quiet">{vis(source)}</p>}
      {(facts ?? []).map((fact) => (
        <p key={fact}>{vis(fact)}</p>
      ))}
    </>
  );
}

/** CodeMirror takes elements, so each part is drawn into one of its own. */
function drawn(content: ComponentChild, tag: string, className = ""): HTMLElement {
  const element = document.createElement(tag);
  element.className = className;
  render(content, element);
  return element;
}

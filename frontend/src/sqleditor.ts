// The text field of a query, made with CodeMirror. One is on the page at a time,
// that of the open query. What was typed, the cursor and what can be undone stay
// with the tab (QueryTab.editor), so going to another tab loses nothing.
//
// The editor lives in a shadow root. There CodeMirror can add its own styles,
// which the window's content security policy forbids in the page itself.
import {
  acceptCompletion,
  autocompletion,
  completionKeymap,
  completionStatus,
  startCompletion,
} from "@codemirror/autocomplete";
import {
  redo,
  undo,
  defaultKeymap,
  history,
  historyKeymap,
  indentLess,
  indentMore,
} from "@codemirror/commands";
import { bracketMatching, indentUnit } from "@codemirror/language";
import { openSearchPanel, search, searchKeymap } from "@codemirror/search";
import { EditorState, type Extension, Prec } from "@codemirror/state";
import {
  EditorView,
  drawSelection,
  highlightSpecialChars,
  keymap,
  lineNumbers,
  type ViewUpdate,
} from "@codemirror/view";
import { editorTheme } from "./editortheme";
import { errorMarks, type ErrorMark, showErrors, sqlColours } from "./sqlmarks";
import { suggest, type SuggestionOption, suggestionParts } from "./suggestions";
import { changed, type QueryTab, state } from "./store";
import { invisibleCharacters } from "./text";

/** The element that the editor is in. Focusing it focuses the text. */
export const EDITOR_ID = "sql-editor";

const FOUR_SPACES = "    ";

let mounted: { tab: QueryTab; view: EditorView } | undefined;
const textListeners: Array<(tab: QueryTab) => void> = [];
const selectionListeners: Array<(tab: QueryTab) => void> = [];

/** Adds what happens when somebody has written in a query. */
export function onTextChange(listener: (tab: QueryTab) => void) {
  textListeners.push(listener);
}

/** Adds what happens when the selection of a query changes, also by writing. */
export function onSelectionChange(listener: (tab: QueryTab) => void) {
  selectionListeners.push(listener);
}

const viewOfTab = (tab: QueryTab) => (mounted?.tab === tab ? mounted.view : undefined);

// ---- the text of a tab, whether it is on the page or not -------------------------

export const newEditorState = (text: string) =>
  EditorState.create({ doc: text, selection: { anchor: text.length }, extensions });

export const textOf = (tab: QueryTab) => tab.editor.doc.toString();

/** Whether the text is no longer the one that was run last, which the results are of. */
export const isEditedSinceRun = (tab: QueryTab) =>
  !!tab.ran && (tab.editor.doc.length !== tab.ran.text.length || textOf(tab) !== tab.ran.text);

/** The selected part; from equals to when nothing is selected. */
export const selectionOf = (tab: QueryTab) => {
  const { from, to } = tab.editor.selection.main;
  return { from, to };
};

/** Selects a part of the text, brings it into sight and puts the cursor there. */
export function selectInText(tab: QueryTab, from: number, to: number) {
  const view = viewOfTab(tab);
  if (!view) return;
  const last = view.state.doc.length;
  view.dispatch({
    selection: { anchor: Math.min(from, last), head: Math.min(to, last) },
    effects: EditorView.scrollIntoView(Math.min(from, last), { y: "center" }),
  });
  view.focus();
}

/** Underlines errors. They go away as soon as the text changes. */
export function markErrors(tab: QueryTab, errors: ErrorMark[]) {
  viewOfTab(tab)?.dispatch({ effects: showErrors.of(errors) });
}

export const focusEditor = () => document.getElementById(EDITOR_ID)?.focus();

export function findInEditor() {
  if (mounted) openSearchPanel(mounted.view);
}

/** Selects everything that is written. */
export const selectAllText = (tab: QueryTab) => selectInText(tab, 0, tab.editor.doc.length);

// ---- on the page ------------------------------------------------------------------

export function editHistory(tab: QueryTab, forward: boolean) {
  const view = viewOfTab(tab);
  if (view) (forward ? redo : undo)(view);
}

export function replaceSelection(tab: QueryTab, before: EditorState, text: string) {
  const view = viewOfTab(tab);
  if (!view || view.state.doc !== before.doc || !view.state.selection.eq(before.selection)) return false;
  view.dispatch(view.state.replaceSelection(text));
  view.focus();
  return true;
}

/** Writes text in place of a part and puts the cursor after it, unless the text has changed since before. */
export function replaceInText(tab: QueryTab, before: EditorState, from: number, to: number, text: string) {
  const view = viewOfTab(tab);
  if (!view || view.state.doc !== before.doc) return false;
  view.dispatch({
    changes: { from, to, insert: text },
    selection: { anchor: from + text.length },
    userEvent: "input",
    scrollIntoView: true,
  });
  view.focus();
  return true;
}

/** Puts the text of a tab into an element. Returns what takes it out again. */
export function mountEditor(tab: QueryTab, host: HTMLElement): () => void {
  const root = host.attachShadow({ mode: "open" });
  const view = new EditorView({ state: tab.editor, root, parent: root, scrollTo: tab.scroll });
  host.focus = () => view.focus();
  mounted = { tab, view };
  return () => {
    tab.scroll = view.scrollSnapshot();
    if (mounted?.view === view) mounted = undefined;
    view.destroy();
  };
}

/** Names the field for a screen reader: the database that the text is for. */
export function labelEditor(tab: QueryTab, label: string) {
  viewOfTab(tab)?.contentDOM.setAttribute("aria-label", label);
}

function followUpdate(update: ViewUpdate) {
  const tab = mounted?.view === update.view ? mounted.tab : undefined;
  if (!tab) return;
  const hadSelection = !update.startState.selection.main.empty;
  const wasEdited = isEditedSinceRun(tab);
  tab.editor = update.state;
  if (update.docChanged) for (const listener of textListeners) listener(tab);
  if (update.docChanged || update.selectionSet) for (const listener of selectionListeners) listener(tab);
  // Run says whether it runs all or only what is selected, and the panel at the
  // right is about the place of the cursor.
  const hasSelection = !update.state.selection.main.empty;
  const hasMoved = update.docChanged || update.selectionSet;
  // The results say whether they are still of this text.
  const isEditedNow = update.docChanged && isEditedSinceRun(tab) !== wasEdited;
  if (isEditedNow || hadSelection !== hasSelection || (state.detailsOpen && hasMoved)) changed();
}

/** Tab writes spaces, or moves whole lines that are selected. After Escape it leaves the field. */
const indentation = [
  {
    key: "Tab",
    run: (view: EditorView) => {
      if (completionStatus(view.state) === "active") return acceptCompletion(view);
      if (!view.state.selection.main.empty) return indentMore(view);
      view.dispatch(view.state.replaceSelection(FOUR_SPACES), { userEvent: "input", scrollIntoView: true });
      return true;
    },
    shift: indentLess,
  },
];

const extensions: Extension = [
  lineNumbers(),
  drawSelection(),
  history(),
  highlightSpecialChars({ addSpecialChars: invisibleCharacters }), // a name cannot hide or turn the text around it
  bracketMatching(),
  indentUnit.of(FOUR_SPACES),
  EditorState.tabSize.of(4),
  EditorState.languageData.of(() => [{ commentTokens: { line: "--", block: { open: "/*", close: "*/" } } }]),
  EditorView.contentAttributes.of({ spellcheck: "false", autocapitalize: "off", autocorrect: "off" }),
  sqlColours,
  errorMarks,
  search({ top: true }),
  autocompletion({
    override: [(context) => (mounted ? suggest(mounted.tab, context) : null)],
    activateOnCompletion: (option) => (option as SuggestionOption).again === true,
    addToOptions: suggestionParts,
    icons: false,
    tooltipClass: () => "suggestions",
  }),
  Prec.high(keymap.of(indentation)),
  keymap.of([
    { key: "Ctrl-Space", run: startCompletion },
    ...completionKeymap,
    ...searchKeymap,
    ...historyKeymap,
    ...defaultKeymap,
  ]),
  EditorView.updateListener.of(followUpdate),
  editorTheme,
];

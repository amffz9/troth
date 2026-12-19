// How the query editor looks. Its rules stand here and not in a style sheet,
// because the editor lives in a shadow root (sqleditor.ts), which the window's
// style sheets do not reach. The colours and type sizes are those of theme.css:
// custom properties do reach it.
import { EditorView } from "@codemirror/view";

const floating = {
  border: "1px solid var(--line)",
  backgroundColor: "var(--float)",
  color: "var(--ink)",
  boxShadow: "0 8px 24px var(--shade)",
};

const text = EditorView.theme({
  "&": { height: "100%", backgroundColor: "var(--page)", color: "var(--ink)" },
  "&.cm-focused": { outline: "none" },
  ".cm-scroller": {
    font: "400 13px/20px var(--mono)",
    fontVariantLigatures: "none",
    scrollbarWidth: "thin",
    scrollbarColor: "var(--line) transparent",
  },
  ".cm-content": { padding: "8px 0 24px", caretColor: "var(--ink)" },
  ".cm-line": { padding: "0 16px 0 8px" },
  "& .cm-content ::selection": { backgroundColor: "color-mix(in srgb, var(--accent) 32%, transparent)" },
  ".cm-gutters": { border: "0", backgroundColor: "var(--page)", color: "var(--muted)" },
  ".cm-lineNumbers .cm-gutterElement": { minWidth: "40px", padding: "0 4px 0 0" },
  ".cm-specialChar": { color: "var(--bad)" },
  "&.cm-focused .cm-matchingBracket, &.cm-focused .cm-nonmatchingBracket": {
    backgroundColor: "var(--sel-off)",
    outline: "none",
  },

  ".sql-keyword": { color: "var(--accent)" },
  ".sql-string": { color: "var(--sql-string)" },
  ".sql-number": { color: "var(--sql-number)" },
  ".sql-comment": { color: "var(--muted)", fontStyle: "italic" },
  ".sql-error": {
    textDecoration: "underline wavy var(--bad) 1.2px",
    textUnderlineOffset: "3px",
    textDecorationSkipInk: "none",
  },
});

const find = EditorView.theme({
  ".cm-panels": { zIndex: "3", backgroundColor: "var(--nav)", color: "var(--ink)", border: "0" },
  ".cm-panels-top": { borderBottom: "1px solid var(--hair)" },
  ".cm-panel.cm-search": {
    padding: "6px 38px 6px 12px",
    maxHeight: "45vh",
    overflow: "auto",
    font: "var(--t-small)",
  },
  ".cm-panel.cm-search label": {
    display: "inline-flex",
    alignItems: "center",
    gap: "4px",
    marginRight: "8px",
    font: "var(--t-small)",
    verticalAlign: "middle",
  },
  ".cm-panel.cm-search input[type=checkbox]": { margin: "0", accentColor: "var(--accent)" },
  ".cm-textfield": {
    padding: "2px 6px",
    border: "1px solid var(--line)",
    backgroundColor: "var(--page)",
    color: "var(--ink)",
    font: "var(--t-body)",
  },
  ".cm-search .cm-button:hover": { borderColor: "var(--accent)", color: "var(--accent)" },
  ".cm-search .cm-button": {
    padding: "3px 8px",
    cursor: "pointer",
    margin: "2px",
    border: "1px solid var(--line)",
    background: "var(--page)",
    color: "var(--ink)",
    font: "var(--t-small)",
  },
  ".cm-panel.cm-search [name=close]": {
    top: "4px",
    right: "8px",
    width: "24px",
    height: "24px",
    color: "var(--ink)",
    font: "18px/24px var(--ui)",
    cursor: "pointer",
  },
  ".cm-searchMatch": { backgroundColor: "var(--warn-field)" },
  ".cm-searchMatch-selected": { backgroundColor: "var(--warn-field)", outline: "1px solid var(--warn)" },
});

const suggestions = EditorView.theme({
  ".cm-tooltip.cm-tooltip-autocomplete": {
    ...floating,
    "& > ul": {
      width: "540px",
      maxWidth: "70vw",
      maxHeight: "268px",
      padding: "4px 0",
      scrollbarWidth: "thin",
    },
    "& > ul > li": {
      display: "flex",
      alignItems: "center",
      gap: "8px",
      minHeight: "24px",
      padding: "2px 12px 2px 8px",
      font: "var(--t-code)",
    },
    "& > ul > li[aria-selected]": { backgroundColor: "var(--sel)", color: "var(--ink)" },
    "& > ul > li[aria-selected] *": { color: "var(--ink)" },
  },
  ".cm-completionLabel": { flex: "1 1 auto", overflowWrap: "anywhere", whiteSpace: "normal" },
  ".cm-completionMatchedText": { color: "var(--accent)", fontWeight: "600", textDecoration: "none" },
  ".suggestion-sign": { flex: "none", width: "15px", color: "var(--muted)" },
  ".suggestion-sign svg": {
    display: "block",
    width: "15px",
    height: "15px",
    fill: "none",
    stroke: "currentColor",
    strokeWidth: "1.3",
    strokeLinecap: "round",
    strokeLinejoin: "round",
  },
  ".suggestion-type": { flex: "none", color: "var(--muted)", font: "var(--t-small)" },
  ".suggestion-source": {
    flex: "none",
    maxWidth: "180px",
    overflow: "hidden",
    textOverflow: "ellipsis",
    whiteSpace: "nowrap",
    color: "var(--muted)",
    font: "var(--t-small)",
  },
  // What is missing from the list, or may be old, stands on top of it.
  ".suggestion-notes": {
    padding: "4px 12px 4px 31px",
    marginBottom: "4px",
    backgroundColor: "var(--warn-field)",
    font: "var(--t-small)",
    whiteSpace: "normal",
  },
  ".cm-tooltip.cm-completionInfo": {
    ...floating,
    maxWidth: "300px",
    padding: "8px 12px",
    font: "var(--t-body)",
    overflowWrap: "anywhere",
  },
  ".cm-completionInfo p": { margin: "0 0 4px" },
  ".cm-completionInfo .quiet": { color: "var(--muted)", font: "var(--t-small)" },
});

export const editorTheme = [text, find, suggestions];

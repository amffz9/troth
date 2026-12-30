// The search of the settings: every group that has the typed words in it stays,
// the others are hidden, and the words are marked where they stand.
import type { RefObject } from "preact";
import { useEffect, useLayoutEffect, useState } from "preact/hooks";
import { TextField } from "./formfields";
import { searchSettings, SETTINGS_SEARCH } from "./windowactions";
import { counted } from "./words";

/** The name of the marks in the style sheet, shared with the search of a text (findbar.tsx). */
const MARK = "found";

export function SettingsSearch(props: { page: RefObject<HTMLElement | null>; sought: string }) {
  const { sought } = props;
  const [found, setFound] = useState(0);
  const words = sought.toLowerCase().split(/\s+/).filter(Boolean);

  useLayoutEffect(() => setFound(showMatching(props.page.current, words)));
  // What the page shows can change while a search stands, as when a connection opens.
  useEffect(() => {
    const page = props.page.current;
    if (!page || !words.length) return;
    const again = new MutationObserver(() => setFound(showMatching(page, words)));
    again.observe(page, { childList: true, characterData: true, subtree: true });
    return () => again.disconnect();
  }, [sought]);
  // Leaving the settings ends the search and takes the marks with it.
  useEffect(
    () => () => {
      CSS.highlights.delete(MARK);
      searchSettings("");
    },
    [],
  );

  return (
    <search
      class="settings-search"
      onKeyDown={(event) => {
        if (event.key !== "Escape" || !sought) return;
        event.stopPropagation();
        searchSettings("");
      }}
    >
      <TextField id={SETTINGS_SEARCH} label="Find a setting" value={sought} onInput={searchSettings} />
      <p class="field-hint" role="status">
        {!words.length
          ? ""
          : found
            ? `${counted(found, "group")} of settings`
            : "No setting has these words."}
      </p>
    </search>
  );
}

/** Hides the groups without all the words, marks the words in the others, and returns how many those are. */
function showMatching(page: HTMLElement | null, words: string[]): number {
  if (!page) return 0;
  const groups = [...page.querySelectorAll<HTMLElement>(".group")];
  const matching = groups.filter((group) => {
    const text = `${group.textContent} ${group.dataset.words ?? ""}`.toLowerCase();
    return words.every((word) => text.includes(word));
  });
  for (const group of groups) group.hidden = !matching.includes(group);
  for (const section of page.querySelectorAll<HTMLElement>(":scope > section"))
    section.hidden = !section.querySelector(".group:not([hidden])");
  CSS.highlights.set(MARK, new Highlight(...matching.flatMap((group) => rangesOf(group, words))));
  return matching.length;
}

/** Where the words stand in the text of an element. */
function rangesOf(element: HTMLElement, words: string[]): Range[] {
  const ranges: Range[] = [];
  const texts = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
  while (texts.nextNode()) {
    const node = texts.currentNode;
    const text = node.nodeValue!.toLowerCase();
    if (text.length !== node.nodeValue!.length) continue; // a letter that is longer in lower case
    for (const word of words)
      for (let at = text.indexOf(word); at >= 0; at = text.indexOf(word, at + word.length)) {
        const range = new Range();
        range.setStart(node, at);
        range.setEnd(node, at + word.length);
        ranges.push(range);
      }
  }
  return ranges;
}

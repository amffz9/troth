// Finding text in the source that is open. The places found are painted by the
// browser (CSS custom highlights), so the text itself stays as it is drawn.
import type { RefObject } from "preact";
import { useEffect, useState } from "preact/hooks";
import { Icon } from "./icons";
import { changed, type ObjectTab, viewOf } from "./store";
import { IconButton } from "./ui";

export function FindBar(props: { tab: ObjectTab; text: RefObject<HTMLElement | null> }) {
  const { tab, text } = props;
  const query = tab.find ?? "";
  const [found, setFound] = useState<Range[]>([]);
  const [at, setAt] = useState(0);
  useEffect(() => {
    setFound(text.current ? findIn(text.current, query) : []);
    setAt(0);
  }, [query, viewOf(tab)?.source?.definition.text]);
  useEffect(() => {
    highlight(found, at);
    return () => highlight([], 0);
  }, [found, at]);

  const next = (step: 1 | -1) => found.length && setAt((at + step + found.length) % found.length);
  return (
    <span class="find">
      <Icon name="search" />
      <input
        id="find"
        aria-label="Find in this text"
        placeholder="Find in this text"
        spellcheck={false}
        autocomplete="off"
        value={query}
        onInput={(event) => {
          tab.find = event.currentTarget.value;
          changed();
        }}
        onKeyDown={(event) => {
          if (event.key === "Enter") next(event.shiftKey ? -1 : 1);
          else if (event.key === "Escape") closeFind(tab, text.current);
          else return;
          event.preventDefault();
          event.stopPropagation();
        }}
      />
      <span role="status">{query && (found.length ? `${at + 1} of ${found.length}` : "none")}</span>
      <IconButton icon="down" label="Next" keys="Enter" onClick={() => next(1)} />
      <IconButton icon="close" label="Close find" keys="Esc" onClick={() => closeFind(tab, text.current)} />
    </span>
  );
}

function closeFind(tab: ObjectTab, text: HTMLElement | null) {
  tab.find = undefined;
  changed();
  text?.focus();
}

/** Every place of a text in an element, over the borders of the pieces it is drawn in. */
function findIn(element: HTMLElement, query: string): Range[] {
  if (!query) return [];
  const pieces: Array<{ node: Node; start: number }> = [];
  let all = "";
  const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
  while (walker.nextNode()) {
    pieces.push({ node: walker.currentNode, start: all.length });
    all += walker.currentNode.nodeValue;
  }
  let piece = 0; // the places come in order, so the search for their pieces only moves on
  const positionOf = (index: number, isEnd: boolean): [Node, number] => {
    while (pieces[piece + 1] && pieces[piece + 1].start + (isEnd ? 1 : 0) <= index) piece++;
    return [pieces[piece].node, index - pieces[piece].start];
  };
  const literal = new RegExp(query.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "gi");
  return [...all.matchAll(literal)].map((match) => {
    const range = document.createRange();
    range.setStart(...positionOf(match.index, false));
    range.setEnd(...positionOf(match.index + match[0].length, true));
    return range;
  });
}

/** Paints the places found, the current one stronger, and brings that into sight. */
function highlight(found: Range[], at: number) {
  const current = found[at];
  CSS.highlights.set("found", new Highlight(...found));
  CSS.highlights.set("found-now", new Highlight(...(current ? [current] : [])));
  current?.startContainer.parentElement?.scrollIntoView({ block: "nearest", inline: "nearest" });
}

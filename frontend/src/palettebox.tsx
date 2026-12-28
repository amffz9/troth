// The box that both palettes are: a field, a list below it that the arrow keys
// walk while the field keeps the focus, and a line at the foot.
import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { closePalette } from "./palette";
import { vis } from "./text";

export interface PaletteEntry {
  id: string;
  /** The whole entry as text, for its tooltip and for a screen reader. */
  inFull: string;
  /** Entries after each other that have the same group stand under it. */
  group?: string;
  isOff?: boolean;
  content: ComponentChildren;
}

const PAGE = 10;

export function PaletteBox(props: {
  mode: string;
  label: string;
  placeholder: string;
  query: string;
  onQuery: (query: string) => void;
  entries: PaletteEntry[];
  /** Called with the entry that was chosen, or -1 when the list has none. keep: opened to stay. */
  onPick: (index: number, keep: boolean) => void;
  /** The line at the foot, which may be about the entry that is selected. */
  foot: (selected: number) => ComponentChildren;
}) {
  const { entries, onPick } = props;
  const [chosen, setChosen] = useState(0);
  const field = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLUListElement>(null);
  const last = entries.length - 1;
  const selected = Math.min(chosen, last); // the list can be shorter than when it was chosen
  useEffect(() => field.current?.focus(), []);
  useEffect(() => {
    list.current?.querySelector("[aria-selected=true]")?.scrollIntoView({ block: "nearest" });
  }, [selected]);

  const steps: Record<string, number> = { ArrowDown: 1, ArrowUp: -1, PageDown: PAGE, PageUp: -PAGE };
  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key in steps) setChosen(stepped(selected, steps[event.key], last));
    else if (event.key === "Enter") onPick(selected, event.ctrlKey || event.metaKey);
    else if (event.key === "Escape") closePalette();
    else return;
    event.preventDefault();
    event.stopPropagation();
  };

  return (
    <div
      class="palette-shade"
      onPointerDown={(event) => {
        if (event.target === event.currentTarget) closePalette();
      }}
    >
      <div
        class="palette"
        role="search"
        aria-label={props.label}
        onFocusOut={(event) => {
          const to = event.relatedTarget as Node | null;
          if (to && !event.currentTarget.contains(to)) closePalette();
        }}
      >
        <div class="palette-head">
          <span class="quiet">{props.mode}</span>
          <input
            id="palette-input"
            ref={field}
            aria-label={props.label}
            placeholder={props.placeholder}
            value={props.query}
            spellcheck={false}
            autocomplete="off"
            role="combobox"
            aria-expanded="true"
            aria-controls="palette-list"
            aria-activedescendant={entries.length ? `pal-${selected}` : undefined}
            onInput={(event) => {
              setChosen(0);
              props.onQuery(event.currentTarget.value);
            }}
            onKeyDown={onKeyDown}
          />
        </div>
        <ul id="palette-list" role="listbox" aria-label={props.label} ref={list}>
          {entries.map((entry, i) => (
            <Entry
              key={entry.id}
              index={i}
              entry={entry}
              isSelected={i === selected}
              startsGroup={!!entry.group && entry.group !== entries[i - 1]?.group}
              onPick={onPick}
            />
          ))}
        </ul>
        <div class="palette-foot">{props.foot(selected)}</div>
      </div>
    </div>
  );
}

/**
 * The entry that a key leads to. An arrow key goes round: down from the last
 * entry is the first one. A page key stops at the end it runs into.
 */
function stepped(from: number, step: number, last: number): number {
  const to = from + step;
  if (Math.abs(step) === 1 && last >= 0) return to > last ? 0 : to < 0 ? last : to;
  return Math.max(0, Math.min(last, to));
}

function Entry(props: {
  index: number;
  entry: PaletteEntry;
  isSelected: boolean;
  startsGroup: boolean;
  onPick: (index: number, keep: boolean) => void;
}) {
  const { index, entry } = props;
  return (
    <>
      {props.startsGroup && (
        <li class="palette-group" role="presentation">
          {vis(entry.group)}
        </li>
      )}
      <li
        id={`pal-${index}`}
        role="option"
        aria-selected={props.isSelected}
        aria-disabled={entry.isOff || undefined}
        title={vis(entry.inFull)}
        onMouseDown={(event) => {
          event.preventDefault(); // the field keeps the focus
          if (event.button === 0) props.onPick(index, event.ctrlKey || event.metaKey);
        }}
      >
        {entry.content}
      </li>
    </>
  );
}

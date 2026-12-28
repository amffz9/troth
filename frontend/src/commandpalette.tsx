// Every action, by name.
import { useState } from "preact/hooks";
import { commands, matching } from "./commands";
import { closePaletteAndRun, openPalette, type OpenPalette } from "./palette";
import { PaletteBox, type PaletteEntry } from "./palettebox";
import { T } from "./ui";
import { shownKeys } from "./words";

/** Nobody reads further down; another word finds it sooner. */
const MOST_SHOWN = 200;

export function CommandPalette(props: { palette: OpenPalette }) {
  const [query, setQuery] = useState(props.palette.query);
  const found = matching(commands(props.palette.on()), query);
  const shown = found.slice(0, MOST_SHOWN);
  const entries = shown.map(({ label, where, keys, off }, i): PaletteEntry => ({
    id: `${i} ${where} ${label}`,
    inFull: `${label}, ${where}`,
    group: where,
    isOff: off !== undefined,
    content: (
      <>
        <T text={label} cls="palette-name" />
        {off !== undefined && <T text={off} cls="quiet" />}
        {keys && <kbd>{shownKeys(keys)}</kbd>}
      </>
    ),
  }));
  const foot = () => {
    if (shown.length < found.length)
      return `${shown.length} of ${found.length} shown. Type more to find one.`;
    if (shown.length && query.trim()) return "The names that fit best come first.";
    if (shown.length) return "What has the focus comes first.";
    return (
      <>
        No action has this name.{" "}
        <button type="button" class="link" onClick={() => openPalette("search", query)}>
          Search names for “{<T text={query} />}”
        </button>
      </>
    );
  };
  return (
    <PaletteBox
      mode="Actions"
      label="Actions"
      placeholder="Type what you want to do"
      query={query}
      onQuery={setQuery}
      entries={entries}
      onPick={(index) => {
        const command = shown[index];
        if (command?.run && command.off === undefined) closePaletteAndRun(command.run);
      }}
      foot={foot}
    />
  );
}

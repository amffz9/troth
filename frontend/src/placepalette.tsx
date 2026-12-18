// The choice of a database, for a new query or for one that moves. Every entry
// names its connection and its environment; one that cannot be read says why.
import { useState } from "preact/hooks";
import { noRead } from "./menuitems";
import { closePaletteAndRun, type OpenPalette } from "./palette";
import { PaletteBox } from "./palettebox";
import { state } from "./store";
import { Access, Glyph, T } from "./ui";

const MOST_SHOWN = 200;

export function PlacePalette(props: { palette: OpenPalette }) {
  const { purpose, then } = props.palette.wanted!;
  const [query, setQuery] = useState(props.palette.query);
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const found = state.conns
    .flatMap((connection) =>
      (connection.databases ?? []).map((database) => ({ profile: connection.profile, database })),
    )
    .filter(({ profile, database }) => {
      const name = `${profile.label} ${database.name}`.toLowerCase();
      return words.every((word) => name.includes(word));
    });
  const shown = found.slice(0, MOST_SHOWN);
  return (
    <PaletteBox
      mode={purpose}
      label={purpose}
      placeholder="Type part of a database or connection"
      query={query}
      onQuery={setQuery}
      entries={shown.map(({ profile, database }) => {
        const off = noRead(database);
        return {
          id: `${profile.id} ${database.id}`,
          inFull: `${database.name} on ${profile.label}`,
          group: profile.label,
          isOff: off !== undefined,
          content: (
            <>
              <Glyph profile={profile} />
              <T text={database.name} cls="palette-name" />
              {off !== undefined && <T text={off} cls="quiet" />}
              <Access readOnly={database.readOnly} tag={database.tag} />
            </>
          ),
        };
      })}
      onPick={(index) => {
        const chosen = shown[index];
        if (!chosen || noRead(chosen.database)) return;
        closePaletteAndRun(() => then({ profile: chosen.profile.id, db: chosen.database.id }));
      }}
      foot={() => {
        if (!found.length) return "No database that Troth knows has this name.";
        if (shown.length < found.length) return `${shown.length} of ${found.length} shown. Type more.`;
        return "Where a query runs changes only when you choose it, or by a USE in its text.";
      }}
    />
  );
}

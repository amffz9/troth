// The search for names in every connection.
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { classIcon, Icon } from "./icons";
import { openFound, search } from "./lookupActions";
import { closePaletteAndRun, type OpenPalette } from "./palette";
import { PaletteBox, type PaletteEntry } from "./palettebox";
import { isTrouble, unitState } from "./states";
import { conn, isUnconfirmed, type State } from "./store";
import { argumentsOf, qualifiedName, quoteName, vis } from "./text";
import type { SearchHit, SearchView } from "./types";
import { Access, Glyph, T } from "./ui";
import { classWord, counted } from "./words";

/** Search results are no held view; only lost contact makes them unconfirmed. */
const SEARCH = "search";

function open(hit: SearchHit | undefined, keep: boolean) {
  if (hit) closePaletteAndRun(() => void openFound(hit.profile, hit.object, { keep }));
}

export function SearchPalette(props: { palette: OpenPalette; appState: State }) {
  const [query, setQuery] = useState(props.palette.query);
  const [view, setView] = useState<SearchView | undefined>();
  const [error, setError] = useState<string | undefined>();
  const [answeredQuery, setAnsweredQuery] = useState<string | undefined>(); // what the results are for
  const picked = useRef<{ keep: boolean } | null>(null); // Enter, before the hits for the typed text were there
  // A layout effect ends at the moment the palette closes; a plain one only after
  // the next drawing, and an answer in between would still open its first hit.
  useLayoutEffect(() => {
    let wanted = true; // until something else is typed, or the palette closes
    const timer = window.setTimeout(
      async () => {
        const result = await search(query);
        if (!wanted) return;
        setView(result.view);
        setError(result.error);
        setAnsweredQuery(query);
        if (picked.current) open(hitsOf(result.view)[0], picked.current.keep);
        picked.current = null;
      },
      query ? 90 : 0,
    );
    return () => {
      wanted = false;
      window.clearTimeout(timer);
    };
  }, [query, props.appState.conns]); // a new list arrives with every event, so the hits follow
  const [isBroad, setBroad] = useState(false);
  const elsewhere = query === props.palette.query && !isBroad ? props.palette.elsewhere : undefined;
  const hitsOf = (found: SearchView | undefined) =>
    (found?.hits ?? []).filter((hit) => !elsewhere || isSameElsewhere(hit, elsewhere));
  const hits = hitsOf(view);
  const broaden = () => {
    setBroad(true);
    if (elsewhere) setQuery(elsewhere.object.name);
    document.getElementById("palette-input")?.focus();
  };
  return (
    <PaletteBox
      mode="Names"
      label="Search names and columns"
      placeholder="Type part of a table or column name"
      query={query}
      onQuery={(typed) => {
        picked.current = null;
        setQuery(typed);
      }}
      entries={hits.map(entryOf)}
      onPick={(index, keep) => {
        // The hits on screen can still be those of the text before. Enter then waits
        // for its own, and never opens a hit of another search.
        if (answeredQuery === query) open(hits[index], keep);
        else picked.current = { keep };
      }}
      foot={(selected) => (
        <>
          {error && (
            <p class="t-bad" role="alert">
              <T text={error} />
            </p>
          )}
          <p class="hit-reasons">
            <T text={hits[selected] && hitState(hits[selected])?.why} />
          </p>
          <p class="coverage" role="status" aria-live="polite" data-query={answeredQuery}>
            {elsewhere && view && (
              <>
                <b>
                  {hits.length
                    ? `In ${counted(hits.length, "other database")}. `
                    : "In no other database searched. "}
                </b>
                <button type="button" class="link" onClick={broaden}>
                  Similar names too
                </button>{" "}
              </>
            )}
            {!elsewhere && view && query && !hits.length && <b>Nothing found in what was searched. </b>}
            {!elsewhere && view && view.total > hits.length && (
              <b>
                {hits.length} of {view.total} shown.{" "}
              </b>
            )}
            {view ? <T text={view.coverage} /> : !error && "Searching…"}
          </p>
        </>
      )}
    />
  );
}

/** Whether a hit is an object of the same kind and name in another database. */
function isSameElsewhere(hit: SearchHit, { profile, object }: NonNullable<OpenPalette["elsewhere"]>) {
  const { key, schema, name } = hit.object;
  const same = (a = "", b = "") => a.toLowerCase() === b.toLowerCase();
  const isHere = hit.profile === profile && key.db === object.key.db;
  const isSameObject =
    key.class === object.key.class && same(name, object.name) && same(schema, object.schema);
  return !hit.column && !isHere && isSameObject;
}

const hitState = (hit: SearchHit) => unitState({ state: "read", mark: hit.mark }, isUnconfirmed(SEARCH));

function entryOf(hit: SearchHit): PaletteEntry {
  const { object, column } = hit;
  const kind = classWord[object.key.class] ?? object.key.class;
  const place = `${hit.connection} › ${hit.database}`;
  const profile = conn(hit.profile)?.profile;
  const state = hitState(hit);
  const name = qualifiedName(object.schema, object.name) + argumentsOf(object.key);
  return {
    id: JSON.stringify([hit.profile, object.key, column?.name]),
    inFull: `${column ? `${column.name}, column of ` : ""}${name}, ${kind}, ${place}`,
    content: (
      <>
        <Icon name={column ? "column" : (classIcon[object.key.class] ?? "info")} />
        <span class="palette-name">
          {column ? (
            <>
              <b>
                <T text={column.name} />
              </b>{" "}
              <span class="quiet">
                <T text={column.type} />, column of <T text={name} />
              </span>
            </>
          ) : (
            <>
              {object.schema && <T text={quoteName(object.schema) + "."} cls="quiet" />}
              <b>
                <T text={quoteName(object.name)} />
              </b>
              {argumentsOf(object.key) && <T text={argumentsOf(object.key)} cls="quiet" />}
            </>
          )}
        </span>
        <span class="where">
          {profile && <Glyph profile={profile} />}
          <T text={place} />
        </span>
        <Access readOnly={hit.readOnly} tag={hit.tag} />
        {state && isTrouble(state) && <span class={`word t-${state.tone}`}>{vis(state.word)}</span>}
      </>
    ),
  };
}

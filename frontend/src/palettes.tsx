// Search and command palettes. They float over the top of the window but do
// not block it: Escape or a click elsewhere closes them, and focus returns.
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { changed, isUnconfirmed, state, type State } from "./store";
import { qualifiedName, vis } from "./text";
import type { SearchHit, SearchView } from "./types";
import { Env, Qual, T, UnitWord } from "./ui";
import { classWord, unconfirmedReason } from "./words";
import { openFound, search } from "./lookupActions";
import { commands, matchScore } from "./commands";
import { focusSoon } from "./focus";

export function openPalette(kind: "search" | "command") {
  if (!state.palette) lastFocus = document.activeElement as HTMLElement | null;
  state.palette = kind;
  changed();
}

export function closePalette() {
  state.palette = null;
  changed();
  const back = lastFocus;
  lastFocus = null;
  focusSoon(() => {
    if (state.palette) return null;
    return back && document.contains(back) ? back : document.getElementById("tree");
  });
}

export function CommandPalette(props: { appState: State }) {
  const [q, setQ] = useState("");
  const all = commands(props.appState);
  const list = (
    q
      ? all
          .map((chosen) => ({ c: chosen, sc: matchScore(chosen.title, q) }))
          .filter((x) => x.sc >= 0)
          .sort((a, b) => a.sc - b.sc)
          .map((x) => x.c)
      : all
  ).slice(0, 200);
  const pick = (i: number) => {
    const chosen = list[i];
    if (!chosen) return;
    closePalette();
    requestAnimationFrame(() => chosen.run());
  };
  const { sel, setSel, onKey } = useListKeys(list.length, pick);
  const ref = useScrollIntoView(sel);
  return (
    <Shell label="Commands">
      <input
        id="palette-input"
        ref={useAutoFocus()}
        aria-label="Command"
        placeholder="Type a command"
        value={q}
        spellcheck={false}
        role="combobox"
        aria-expanded="true"
        aria-controls="palette-list"
        aria-activedescendant={list.length ? `pal-${sel}` : undefined}
        onInput={(e) => {
          setQ((e.currentTarget as HTMLInputElement).value);
          setSel(0);
        }}
        onKeyDown={onKey}
      />
      <ul id="palette-list" role="listbox" ref={ref}>
        {list.map((chosen, i) => (
          <li
            key={chosen.id}
            id={`pal-${i}`}
            data-i={i}
            role="option"
            aria-selected={i === sel}
            class={i === sel ? "sel" : ""}
            onMouseDown={(e) => {
              e.preventDefault();
              pick(i);
            }}
          >
            <T text={chosen.title} />
            {chosen.hint && <kbd>{chosen.hint}</kbd>}
          </li>
        ))}
        {!list.length && <li class="quiet">No command matches.</li>}
      </ul>
    </Shell>
  );
}

function open(hit: SearchHit | undefined) {
  if (!hit) return;
  closePalette();
  requestAnimationFrame(() => void openFound(hit.profile, hit.object));
}

export function SearchPalette(props: { appState: State }) {
  const [q, setQ] = useState("");
  const [view, setView] = useState<SearchView | undefined>();
  const [error, setError] = useState<string | undefined>();
  const [answeredQuery, setAnsweredQuery] = useState<string | undefined>(); // what the results are for
  const enterPressed = useRef(false); // before the hits for the typed text were there
  // A layout effect ends at the moment the palette closes; a plain one only after
  // the next drawing, and an answer in between would still open its first hit.
  useLayoutEffect(() => {
    let wanted = true; // until something else is typed, or the palette closes
    const timer = window.setTimeout(
      async () => {
        const result = await search(q);
        if (!wanted) return;
        setView(result.view);
        setError(result.error);
        setAnsweredQuery(q);
        if (enterPressed.current) open(result.view?.hits?.[0]);
        enterPressed.current = false;
      },
      q ? 90 : 0,
    );
    return () => {
      wanted = false;
      window.clearTimeout(timer);
    };
  }, [q, props.appState.conns]); // a new list arrives with every event, so the hits follow
  const hits = view?.hits ?? [];
  // The hits on screen can still be those of the text before. Enter then waits
  // for its own, and never opens a hit of another search.
  const pick = (i: number) => {
    if (answeredQuery === q) open(hits[i]);
    else enterPressed.current = true;
  };
  const { sel, setSel, onKey } = useListKeys(hits.length, pick);
  const ref = useScrollIntoView(sel);
  const hitReasons = isUnconfirmed(SEARCH) ? unconfirmedReason : (hits[sel]?.mark.reasons ?? []).join(" ");
  return (
    <Shell label="Search names and columns">
      <input
        id="palette-input"
        ref={useAutoFocus()}
        aria-label="Search names and columns"
        placeholder="Search tables, views, routines and columns"
        value={q}
        spellcheck={false}
        role="combobox"
        aria-expanded="true"
        aria-controls="palette-list"
        aria-activedescendant={hits.length ? `pal-${sel}` : undefined}
        onInput={(e) => {
          enterPressed.current = false;
          setQ((e.currentTarget as HTMLInputElement).value);
          setSel(0);
        }}
        onKeyDown={onKey}
      />
      <ul id="palette-list" role="listbox" ref={ref} class="hits">
        {hits.map((hit, i) => (
          <li
            key={`${hit.profile}-${JSON.stringify(hit.object.key)}-${hit.column?.name ?? ""}`}
            id={`pal-${i}`}
            data-i={i}
            role="option"
            aria-selected={i === sel}
            class={i === sel ? "sel" : ""}
            onMouseDown={(e) => {
              e.preventDefault();
              pick(i);
            }}
            title={`${vis(hit.connection)} › ${vis(hit.database)} › ${vis(qualifiedName(hit.object.schema, hit.object.name))}`}
          >
            <Qual schema={hit.object.schema} name={hit.object.name} />
            <span class="kind">
              {hit.column ? (
                <>
                  column <T text={hit.column.name} cls="id" /> <T text={hit.column.type} />
                </>
              ) : (
                <T text={classWord[hit.object.key.class] ?? hit.object.key.class} />
              )}
            </span>
            <span class="where">
              <T text={hit.connection} /> › <T text={hit.database} cls="id" />
            </span>
            <Env env={hit.environment} />
            {hit.mark.kind && (
              <UnitWord unit={{ state: "read", mark: hit.mark }} unconfirmed={isUnconfirmed(SEARCH)} />
            )}
          </li>
        ))}
        {!hits.length && view && <li class="quiet">No results.</li>}
      </ul>
      {error && (
        <div class="banner t-bad" role="alert">
          <T text={error} />
        </div>
      )}
      {hitReasons && (
        <div class="quiet small pad hit-reasons">
          <T text={hitReasons} />
        </div>
      )}
      <div class="coverage" role="status" aria-live="polite" data-query={answeredQuery}>
        {view && view.total > hits.length && (
          <strong class="truncated">
            {hits.length} of {view.total} shown.{" "}
          </strong>
        )}
        {view ? <T text={view.coverage} /> : "Searching…"}
      </div>
    </Shell>
  );
}

/** Search results are no held view; only lost contact makes them unconfirmed. */
const SEARCH = "search";

let lastFocus: HTMLElement | null = null;

function useListKeys(count: number, pick: (i: number) => void) {
  const [chosen, setSel] = useState(0);
  const last = Math.max(0, count - 1);
  const sel = Math.min(chosen, last); // the list can be shorter than when it was chosen
  const onKey = (e: KeyboardEvent) => {
    if (e.key === "ArrowDown") {
      setSel(Math.min(last, sel + 1));
      e.preventDefault();
    } else if (e.key === "ArrowUp") {
      setSel(Math.max(0, sel - 1));
      e.preventDefault();
    } else if (e.key === "PageDown") {
      setSel(Math.min(last, sel + 10));
      e.preventDefault();
    } else if (e.key === "PageUp") {
      setSel(Math.max(0, sel - 10));
      e.preventDefault();
    } else if (e.key === "Enter") {
      pick(sel); // also without a hit: the search waits for its own
      e.preventDefault();
    } else if (e.key === "Escape") {
      closePalette();
      e.preventDefault();
      e.stopPropagation();
    }
  };
  return { sel, setSel, onKey };
}

function useAutoFocus() {
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => {
    ref.current?.focus();
  }, []);
  return ref;
}

function useScrollIntoView(sel: number) {
  const ref = useRef<HTMLUListElement>(null);
  useEffect(() => {
    ref.current?.querySelector(`[data-i="${sel}"]`)?.scrollIntoView({ block: "nearest" });
  }, [sel]);
  return ref;
}

function Shell(props: { label: string; children: preact.ComponentChildren }) {
  return (
    <div
      class="palette"
      role="search"
      aria-label={props.label}
      onFocusOut={(e) => {
        const to = (e as FocusEvent).relatedTarget as Node | null;
        if (to && !(e.currentTarget as HTMLElement).contains(to)) closePalette();
      }}
    >
      {props.children}
    </div>
  );
}

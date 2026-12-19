import { shownKeys } from "./words";
// The first row above the page: where you are. It is the one spot that tells
// the connection, the database and the environment, so a page never has to, and
// it is red for as long as that is a live database.
import { openPalette } from "./palette";
import { useRef } from "preact/hooks";
import { explorerIsOverlay } from "./layout";
import { toggleDetails, toggleExplorer } from "./windowactions";
import { placeMenu } from "./tabmenu";
import { databaseOf } from "./tabtext";
import { useOverflow } from "./fits";
import { openMenuFor, openMenuUnder } from "./menu";
import { readObject } from "./objectActions";
import { goToTabsOf, openPlaces, placeOfTab, tabsIn } from "./opentabs";
import { placeName } from "./places";
import { moveInRow } from "./rowkeys";
import { openObjectState } from "./states";
import {
  activeTab,
  conn,
  dbView,
  isUnconfirmed,
  type ObjectTab,
  type Place,
  type State,
  tabPlace,
  viewOf,
} from "./store";
import { hhmm, hhmmss, vis } from "./text";
import { Access, Glyph, IconButton, T } from "./ui";
import { Icon } from "./icons";
import { accessWord, counted, unverifiedTLSReason } from "./words";

export function PlaceRow(props: { appState: State }) {
  const row = useRef<HTMLDivElement>(null);
  const tab = activeTab();
  const here = tab ? placeOfTab(tab) : null;
  const places = openPlaces();
  const overflows = useOverflow(row, here);
  const place = tab && tabPlace(tab);
  return (
    <header class="place-row">
      {explorerIsOverlay() && (
        <IconButton
          id="toggle-explorer"
          icon="explorer"
          label="Explorer"
          keys="Ctrl+1"
          pressed={props.appState.explorerOpen}
          onClick={toggleExplorer}
        />
      )}
      <div
        ref={row}
        class="places"
        role="tablist"
        aria-label="Places"
        onKeyDown={(event) => {
          const to = here === null ? undefined : moveInRow(event.key, places.indexOf(here), places.length);
          if (to === undefined) return;
          goToTabsOf(places[to], true);
          event.preventDefault();
        }}
      >
        {places.map((id) => (
          <PlaceTab key={id} id={id} isHere={id === here} />
        ))}
      </div>
      {overflows && (
        <IconButton
          icon="down"
          label="All places"
          onClick={(event) =>
            openMenuUnder(event.currentTarget, {
              head: { title: "Places" },
              groups: [
                places.map((id) => ({
                  label: nameOfPlace(tabPlace(tabsIn(id)[0])),
                  note: counted(tabsIn(id).length, "tab"),
                  on: id === here,
                  choice: "radio" as const,
                  run: () => goToTabsOf(id),
                })),
              ],
            })
          }
        />
      )}
      <div class="place-side">
        <div class="find-tools">
          <button
            class="global-search"
            type="button"
            title={`Search all connections (` + shownKeys("Ctrl+K") + ")"}
            aria-label="Search all connections"
            onClick={() => openPalette("search")}
          >
            <Icon name="search" />
            <span>Search objects</span>
            <kbd>{shownKeys("Ctrl+K")}</kbd>
          </button>
          <IconButton
            icon="command"
            label="Command palette"
            keys="Ctrl+Shift+P"
            onClick={() => openPalette("command")}
          />
        </div>
        {tab?.kind === "object" && <ReadAt tab={tab} />}
        {place && (
          <IconButton
            id="toggle-details"
            icon="details"
            label="How this is known"
            keys="Ctrl+I"
            pressed={props.appState.detailsOpen}
            onClick={toggleDetails}
          />
        )}
      </div>
    </header>
  );
}

const nameOfPlace = (place: Place | undefined) => (place ? placeName(place) : "Troth");

/** What queries may do in a place, and its tag: the database's own, or the connection's. */
function accessOf(place: Place): { readOnly: boolean; tag: string } | undefined {
  if (place.db !== undefined) return dbView(place.profile, place.db);
  const profile = conn(place.profile)?.profile;
  return profile && { readOnly: !profile.allowChanges, tag: profile.tag ?? "" };
}

function PlaceTab(props: { id: string; isHere: boolean }) {
  const { id, isHere } = props;
  const place = tabPlace(tabsIn(id)[0]);
  const connection = place && conn(place.profile);
  const database = place?.db === undefined ? undefined : dbView(place.profile, place.db);
  const access = place && accessOf(place);
  const isUnverified = connection?.profile.tlsPolicy === "trust-unverified";
  const inFull = [
    nameOfPlace(place),
    access?.tag,
    access && accessWord(access.readOnly),
    isUnverified && unverifiedTLSReason,
  ];
  const said = vis(inFull.filter(Boolean).join(", "));
  return (
    <button
      type="button"
      role="tab"
      class={"place" + (isHere ? " here" : "")}
      aria-selected={isHere}
      aria-haspopup={isHere ? "menu" : undefined}
      aria-controls="panel"
      tabIndex={isHere ? 0 : -1}
      title={said}
      onClick={(event) => {
        // The place that is open already has nowhere to go to, so it opens its menu.
        if (isHere) openMenuUnder(event.currentTarget, placeMenu(id));
        else goToTabsOf(id);
      }}
      onContextMenu={(event) => openMenuFor(event, placeMenu(id))}
    >
      {connection && <Glyph profile={connection.profile} />}
      <span class="place-name">
        <T text={connection?.profile.label ?? "Troth"} />
        {database && (
          <>
            <span class="separator">›</span>
            <T text={database.name} />
          </>
        )}
      </span>
      {access && <Access readOnly={access.readOnly} tag={access.tag} inFull />}
      {isUnverified && <span class="word">certificate not verified</span>}
      {isHere && <Icon name="down" />}
    </button>
  );
}

/**
 * When the open object was read, which is also the button that reads it again.
 * Anything that is not current tells its time in the band above the page, and
 * never here, where it would look current.
 */
function ReadAt(props: { tab: ObjectTab }) {
  const { tab } = props;
  const database = databaseOf(tab);
  const readAt = viewOf(tab)?.unit.mark.at;
  const state = openObjectState(viewOf(tab), database, isUnconfirmed(tab.id));
  if (!readAt || state?.old || tab.busy || viewOf(tab)?.unit.state !== "read") return null;
  const refusal = database && !database.read.allow ? database.read.reason : undefined;
  return (
    <button
      type="button"
      id="read-at"
      class="read-at"
      aria-disabled={refusal !== undefined || undefined}
      title={`Read at ${hhmmss(readAt)}. ${refusal !== undefined ? vis(refusal) : "Press to read it again (F5)"}`}
      onClick={() => refusal === undefined && void readObject(tab)}
    >
      {refusal === undefined && <Icon name="refresh" />}
      read {hhmm(readAt)}
    </button>
  );
}

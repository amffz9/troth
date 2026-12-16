// The strip of open tabs. Each tab names, as text, the connection, the
// database and the object, plus the environment when it is live or unset, so
// two tabs for the same object name in different databases never look alike
// (design §7: label, database and environment are always on screen).
import { activate, closeTab, conn, cycleTab, dbView, type ObjectTab, type State, type Tab } from "./store";
import type { DatabaseView, Profile } from "./types";
import { vis } from "./text";
import { Chip, Env, Id } from "./ui";

/** Short words for the kind of tab, shown before the location. */
const shortKind: Record<string, string> = {
  table: "TBL",
  view: "VIEW",
  procedure: "PROC",
  function: "FUNC",
  synonym: "SYN",
  sequence: "SEQ",
  trigger: "TRG",
  "db-trigger": "DB TRG",
  constraint: "CONS",
  approval: "DATABASES",
  connection: "CONNECTION",
  verify: "VERIFY",
};

export function Tabs(props: { appState: State }) {
  const tabs = props.appState.tabs;
  if (!tabs.length) return null;
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === "ArrowRight") {
      cycleTab(1);
      e.preventDefault();
    }
    if (e.key === "ArrowLeft") {
      cycleTab(-1);
      e.preventDefault();
    }
  };
  return (
    <div class="tabs" role="tablist" aria-label="Open tabs" onKeyDown={onKeyDown}>
      {tabs.map((tab) => (
        <TabButton key={tab.id} tab={tab} active={tab.id === props.appState.active} />
      ))}
    </div>
  );
}

function TabButton(props: { tab: Tab; active: boolean }) {
  const place = tabPlace(props.tab);
  const fullText = tabText(props.tab, place);
  return (
    <div class={"tab" + (props.active ? " on" : "")}>
      <button
        type="button"
        role="tab"
        id={tabDomId(props.tab)}
        aria-controls="panel"
        aria-selected={props.active}
        tabIndex={props.active ? 0 : -1}
        title={fullText}
        onClick={() => activate(props.tab.id)}
      >
        <span class="tk">{shortKind[tabKind(props.tab)] ?? tabKind(props.tab)}</span>
        {place.profile && <Chip profile={place.profile} />}
        {place.database && (
          <>
            <span class="sep" aria-hidden="true">
              ›
            </span>
            <Id text={place.database.name} />
          </>
        )}
        {place.subject && (
          <>
            <span class="sep" aria-hidden="true">
              ›
            </span>
            <Id text={place.subject} />
          </>
        )}
        {place.formerName && (
          <span class="quiet">
            was <Id text={place.formerName} />
          </span>
        )}
        {place.database && showsEnvironment(place.database) && <Env env={place.database.environment} />}
      </button>
      <button
        type="button"
        class="x"
        tabIndex={-1}
        aria-label={`Close ${fullText}`}
        onClick={() => closeTab(props.tab.id)}
      >
        ×
      </button>
    </div>
  );
}

// Element ids of tab buttons, by which the panel names the tab it shows. The
// tab objects are the keys, so a tab keeps its id when a save renames it.
const domIds = new WeakMap<Tab, string>();
let tabsSeen = 0;

export function tabDomId(tab: Tab): string {
  let id = domIds.get(tab);
  if (!id) {
    id = `tab-${++tabsSeen}`;
    domIds.set(tab, id);
  }
  return id;
}

interface TabPlace {
  profile?: Profile;
  database?: DatabaseView;
  subject?: string;
  formerName?: string;
}

/** Where a tab points: connection, database and object, as far as each applies. */
function tabPlace(tab: Tab): TabPlace {
  const connection = "profile" in tab && tab.profile ? conn(tab.profile) : undefined;
  const findDatabase = (id: string) => connection && dbView(connection.profile.id, id);
  switch (tab.kind) {
    case "object":
      return {
        profile: connection?.profile,
        database: findDatabase(tab.key.db),
        subject: tab.title,
        formerName: formerName(tab),
      };
    case "verify":
      return { profile: connection?.profile, database: findDatabase(tab.db) };
    case "approval":
      return { profile: connection?.profile };
    case "connection":
      return tab.profile ? { profile: connection?.profile } : { subject: "New connection" };
  }
}

/** The name a tab was opened under, when the object has another name now. */
export function formerName(tab: ObjectTab): string | undefined {
  return tab.openedAs === tab.title ? undefined : tab.openedAs;
}

function tabKind(tab: Tab): string {
  return tab.kind === "object" ? tab.key.class : tab.kind;
}

/** Live and unset (treated as live) are named on the tab; dev and staging are quiet. */
function showsEnvironment(d: DatabaseView): boolean {
  return d.environment === "live" || d.environment === "";
}

/** The tab as one line of text, for its tooltip and the close button's name. */
export function tabText(tab: Tab, place = tabPlace(tab)): string {
  const subject = place.formerName ? `${place.subject} (was ${place.formerName})` : place.subject;
  const parts = [place.profile?.label, place.database?.name, subject].filter((p): p is string => !!p);
  const env =
    place.database && showsEnvironment(place.database) ? ` (${place.database.environment || "unset"})` : "";
  return vis(`${shortKind[tabKind(tab)] ?? tabKind(tab)} ${parts.join(" › ")}${env}`);
}

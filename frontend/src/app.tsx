// The window: context bar, explorer, open tabs, details panel and status
// line (design §7). Each part reads the shared state and draws it.
import { useEffect } from "preact/hooks";
import { ObjectPanel } from "./objectview";
import { ChangedDatabasesPanel } from "./changeddatabases";
import { ConnectionPanel } from "./connectionform";
import { VerifyPanel } from "./verify";
import { CommandPalette, SearchPalette, openPalette } from "./palettes";
import {
  activeTab,
  changed,
  conn,
  currentTarget,
  dbView,
  state,
  targetId,
  useStore,
  type State,
} from "./store";
import { Tabs, tabDomId } from "./tabs";
import { shownExplorerWidth, Splitter } from "./splitter";
import { Explorer } from "./tree";
import { Btn, Chip, Env, Id, StateWord, T } from "./ui";
import { availabilityWord, connectionWord, identityWord } from "./words";
import { handleKey } from "./keys";
import { DetailsPanel } from "./details";
import { newConnection } from "./connectionActions";
import { toggleDetails } from "./commands";
import { selectedRowText } from "./treerows";
import { connectionsUnconfirmed, dismissWarnings, showDetailsOf } from "./heldViews";
import { hhmmss } from "./text";

export function App() {
  const appState = useStore();
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => handleKey(e);
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);
  useEffect(() => {
    window.addEventListener("resize", changed); // the explorer's width has a limit
    return () => window.removeEventListener("resize", changed);
  }, []);
  // An open details panel follows what the user is looking at.
  const detailsTarget = appState.detailsOpen ? targetId(currentTarget()) : null;
  useEffect(() => {
    if (state.detailsOpen) showDetailsOf(currentTarget());
  }, [detailsTarget]);
  return (
    <div class={"app " + (appState.detailsOpen ? "with-details" : "")}>
      <ContextBar appState={appState} />
      <div class="strips">
        <LostContactStrip appState={appState} />
        <WarningsStrip appState={appState} />
      </div>
      <div class="main" style={{ gridTemplateColumns: mainColumns(appState) }}>
        <Explorer appState={appState} />
        <Splitter />
        <section class="work" aria-label="Open tabs">
          <Tabs appState={appState} />
          <Panel appState={appState} />
        </section>
        {appState.detailsOpen && <DetailsPanel appState={appState} />}
      </div>
      <StatusLine appState={appState} />
      {appState.palette === "search" && <SearchPalette appState={appState} />}
      {appState.palette === "command" && <CommandPalette appState={appState} />}
    </div>
  );
}

/** Shown for as long as the program does not answer; it cannot be dismissed. */
function LostContactStrip(props: { appState: State }) {
  const since = props.appState.contactLost;
  if (since === undefined) return null;
  return (
    <div class="lost-contact" role="alert">
      <strong>✕ NO CONTACT</strong>
      <span>
        The window has lost contact with the program since {hhmmss(since)}. What is shown may be out of date.
        The window keeps trying.
      </span>
    </div>
  );
}

/**
 * The core's warnings about the program's own files, under the top bar until
 * dismissed. Text goes through T, like every other value.
 */
function WarningsStrip(props: { appState: State }) {
  const warnings = props.appState.warnings;
  if (!warnings.length) return null;
  return (
    <div class="warnings" role="alert">
      <span class="g" aria-hidden="true">
        ⚠
      </span>
      <ul>
        {warnings.map((warning, i) => (
          <li key={i}>
            <T text={warning} />
          </li>
        ))}
      </ul>
      <Btn id="dismiss-warnings" cls="small" about="warnings" onClick={dismissWarnings}>
        Dismiss
      </Btn>
    </div>
  );
}

/** Label, database and environment of what the user is looking at, always as text. */
function ContextBar(props: { appState: State }) {
  const appState = props.appState;
  const target = currentTarget();
  const targetConnection = target ? conn(target.profile) : undefined;
  const targetDatabase = target?.db ? dbView(target.profile, target.db) : undefined;
  const modifierKey = appState.info?.platform.modifier ?? "Ctrl";
  return (
    <header class="ctx" aria-label="Current connection">
      <span class="brand">Troth{appState.info?.demo && <span class="demo">DEMO DATA</span>}</span>
      {targetConnection ? (
        <span class="where">
          <span class="lbl">connection</span>
          <Chip profile={targetConnection.profile} />
          <StateWord word={connectionWord(targetConnection, connectionsUnconfirmed())} />
          <span class="lbl">database</span>
          {targetDatabase ? <Id text={targetDatabase.name} /> : <span class="quiet">none selected</span>}
          <span class="lbl">environment</span>
          {targetDatabase ? <Env env={targetDatabase.environment} /> : <span class="quiet">–</span>}
          {targetDatabase && targetDatabase.identity !== "matching" && (
            <StateWord word={identityWord[targetDatabase.identity]} />
          )}
          {targetDatabase &&
            targetDatabase.availability !== "online" &&
            targetDatabase.identity === "matching" && (
              <StateWord word={availabilityWord[targetDatabase.availability]} />
            )}
          {targetDatabase && targetDatabase.coverage !== "full" && (
            <span class="quiet">visible to this login</span>
          )}
        </span>
      ) : (
        <span class="where quiet">No connection selected</span>
      )}
      <span class="grow" />
      <Btn cls="small" onClick={() => openPalette("search")} kbd={`${modifierKey}+K`}>
        Search
      </Btn>
      <Btn cls="small" onClick={() => openPalette("command")} kbd={`${modifierKey}+Shift+P`}>
        Commands
      </Btn>
      <Btn cls="small" onClick={toggleDetails} kbd={`${modifierKey}+I`}>
        Details
      </Btn>
    </header>
  );
}

function Panel(props: { appState: State }) {
  const tab = activeTab();
  const name = tab ? { "aria-labelledby": tabDomId(tab) } : { "aria-label": "Open tab" };
  return (
    <div
      id="panel"
      class="panel"
      tabIndex={-1}
      role="tabpanel"
      {...name}
      onFocusIn={() => {
        if (state.area !== "content") {
          state.area = "content";
          changed();
        }
      }}
    >
      {!tab && <Welcome appState={props.appState} />}
      {tab?.kind === "object" && <ObjectPanel tab={tab} />}
      {tab?.kind === "changed" && <ChangedDatabasesPanel tab={tab} />}
      {tab?.kind === "connection" && <ConnectionPanel tab={tab} />}
      {tab?.kind === "verify" && <VerifyPanel tab={tab} />}
    </div>
  );
}

function Welcome(props: { appState: State }) {
  const modifierKey = props.appState.info?.platform.modifier ?? "Ctrl";
  return (
    <div class="welcome">
      <p>
        Select a table in the explorer, or search names with <kbd>{modifierKey}+K</kbd>.
      </p>
      <table class="grid keys">
        <tbody>
          <tr>
            <td>
              <kbd>{modifierKey}+K</kbd>
            </td>
            <td>Search names; the last line says what was searched</td>
          </tr>
          <tr>
            <td>
              <kbd>{modifierKey}+Shift+P</kbd>
            </td>
            <td>Every action, by name</td>
          </tr>
          <tr>
            <td>
              <kbd>{modifierKey}+1</kbd> / <kbd>{modifierKey}+2</kbd>
            </td>
            <td>Explorer / open tab</td>
          </tr>
          <tr>
            <td>
              <kbd>{modifierKey}+I</kbd>
            </td>
            <td>Details: evidence, coverage, what a read does not prove</td>
          </tr>
          <tr>
            <td>
              <kbd>{modifierKey}+R</kbd>
            </td>
            <td>Refresh what is selected</td>
          </tr>
          <tr>
            <td>
              <kbd>{modifierKey}+W</kbd>, <kbd>Ctrl+Tab</kbd>
            </td>
            <td>Close tab, next tab</td>
          </tr>
        </tbody>
      </table>
      <Btn onClick={newConnection}>New connection</Btn>
    </div>
  );
}

/** Explorer, splitter, open tab and, when shown, details. */
function mainColumns(appState: State): string {
  return (
    `${shownExplorerWidth(appState)}px 5px minmax(0, 1fr)` +
    (appState.detailsOpen ? " minmax(300px, 26%)" : "")
  );
}

/**
 * The selected explorer row in full. Row notes are cut to fit the explorer;
 * this shows all of the state text for the row that has keyboard focus.
 */
function RowStatus(props: { appState: State }) {
  const text = props.appState.area === "tree" ? selectedRowText(props.appState) : null;
  if (text)
    return (
      <span id="row-status" class="row-status">
        {text}
      </span>
    );
  return (
    <span class="quiet">
      {props.appState.info ? `${props.appState.info.platform.os}/${props.appState.info.platform.arch}` : ""}
    </span>
  );
}

function StatusLine(props: { appState: State }) {
  const currentNotice = props.appState.notice;
  return (
    <footer class="status">
      <div class="status-msg" role="status" aria-live="polite">
        {currentNotice ? (
          <>
            <span class={`st t-${currentNotice.tone}`}>
              <T text={currentNotice.text} />
            </span>
            <Btn
              cls="small"
              about="message"
              onClick={() => {
                state.notice = null;
                changed();
              }}
            >
              Dismiss
            </Btn>
          </>
        ) : (
          <RowStatus appState={props.appState} />
        )}
      </div>
    </footer>
  );
}

// The window: the explorer at the left, what is open beside it, the details at
// the right and the status line (design §7). Each part reads the shared state
// and draws it.
import { useEffect, useLayoutEffect } from "preact/hooks";
import { ChangedDatabasesPanel } from "./changeddatabases";
import { ConnectionPanel } from "./connectionform";
import { DetailsPanel } from "./details";
import { dismissWarnings, showDetailsOf } from "./heldViews";
import { handleKey, handleKeyUp } from "./keys";
import { detailsAreOverlay, layoutProperties } from "./layout";
import { MenuLayer } from "./menuview";
import { MessageList } from "./messagelist";
import { NothingOpen } from "./nothingopen";
import { ObjectPage } from "./objectview";
import { handlePageKey } from "./page";
import { CommandPalette, SearchPalette } from "./palettes";
import { PlaceRow } from "./placerow";
import { QuestionBar } from "./questionbar";
import { Splitter } from "./splitter";
import { StatusLine } from "./statusline";
import { activeTab, changed, currentTarget, placeId, state, type State, type Tab, useStore } from "./store";
import { tabDomId, TabRow } from "./tabrow";
import { hhmmss } from "./text";
import { noteArrival } from "./trail";
import { Explorer } from "./tree";
import { Btn, T } from "./ui";
import { VerifyPanel } from "./verify";

export function App() {
  const appState = useStore();
  useEffect(listenToWindow, []);
  useLayoutEffect(noteArrival); // after every drawing: the explorer and Back follow what is open
  // An open details panel follows what the user is looking at.
  const detailsTarget = appState.detailsOpen ? placeId(currentTarget()) : null;
  useEffect(() => {
    if (state.detailsOpen) showDetailsOf(currentTarget());
  }, [detailsTarget]);
  return (
    <div class={"app " + detailsClass(appState)} style={layoutProperties()}>
      <div class="strips">
        <LostContact appState={appState} />
        <WarningsStrip appState={appState} />
      </div>
      <div class="main">
        <Explorer appState={appState} />
        <Splitter />
        <section class="work" aria-label="What is open">
          <PlaceRow appState={appState} />
          <TabRow appState={appState} />
          <QuestionBar appState={appState} />
          <Page appState={appState} />
        </section>
        {appState.detailsOpen && <DetailsPanel appState={appState} />}
      </div>
      <StatusLine appState={appState} />
      <MessageList appState={appState} />
      <MenuLayer appState={appState} />
      {appState.palette === "search" && <SearchPalette appState={appState} />}
      {appState.palette === "command" && <CommandPalette appState={appState} />}
    </div>
  );
}

function listenToWindow() {
  window.addEventListener("keydown", handleKey, true);
  window.addEventListener("keyup", handleKeyUp, true);
  window.addEventListener("resize", changed); // the explorer's width has a limit
  return () => {
    window.removeEventListener("keydown", handleKey, true);
    window.removeEventListener("keyup", handleKeyUp, true);
    window.removeEventListener("resize", changed);
  };
}

const detailsClass = (appState: State) =>
  !appState.detailsOpen ? "" : detailsAreOverlay() ? "details-over-page" : "details-beside-page";

/** Shown for as long as the program does not answer; it cannot be dismissed. */
function LostContact(props: { appState: State }) {
  const since = props.appState.contactLost;
  if (since === undefined) return null;
  return (
    <p class="lost-contact" role="alert">
      <b>No contact with the program since {hhmmss(since)}.</b> Everything here is from before and may be out
      of date. The window keeps trying.
    </p>
  );
}

/** The core's warnings about the program's own files, until dismissed. */
function WarningsStrip(props: { appState: State }) {
  const { warnings } = props.appState;
  if (!warnings.length) return null;
  return (
    <div class="warnings" role="alert">
      <ul>
        {warnings.map((warning, i) => (
          <li key={i}>
            <T text={warning} />
          </li>
        ))}
      </ul>
      <Btn id="dismiss-warnings" about="warnings" onClick={dismissWarnings}>
        Dismiss
      </Btn>
    </div>
  );
}

function Page(props: { appState: State }) {
  const tab = activeTab();
  const name = tab ? { "aria-labelledby": tabDomId(tab) } : { "aria-label": "Nothing is open" };
  return (
    <div
      id="panel"
      class="panel"
      tabIndex={-1}
      role="tabpanel"
      {...name}
      onKeyDown={(event) => handlePageKey(event, event.currentTarget)}
      onFocusIn={() => {
        if (state.area !== "content") {
          state.area = "content";
          changed();
        }
      }}
    >
      {tab ? <PageOf key={tab.id} tab={tab} /> : <NothingOpen appState={props.appState} />}
    </div>
  );
}

function PageOf(props: { tab: Tab }) {
  const { tab } = props;
  switch (tab.kind) {
    case "object":
      return <ObjectPage tab={tab} />;
    case "changed":
      return <ChangedDatabasesPanel tab={tab} />;
    case "connection":
      return <ConnectionPanel tab={tab} />;
    case "verify":
      return <VerifyPanel tab={tab} />;
  }
}

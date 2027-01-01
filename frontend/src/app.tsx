// The window: the explorer at the left, what is open beside it, the details at
// the right and the status line (design §7). Each part reads the shared state
// and draws it.
import { useEffect, useLayoutEffect, useErrorBoundary } from "preact/hooks";
import { AttentionPage } from "./attentionpage";
import { CertificatePage } from "./certificatepage";
import { CommandPalette } from "./commandpalette";
import { ConnectionForm } from "./connectionform";
import { DetailsPanel } from "./details";
import { EditorNotice } from "./editornotice";
import { showDetailsOf } from "./heldViews";
import { handleKey, handleKeyUp, handleMouseUp } from "./keys";
import { detailsAreOverlay, explorerIsOverlay, layoutProperties } from "./layout";
import { MenuLayer } from "./menuview";
import { MessageList } from "./messagelist";
import { NothingOpen } from "./nothingopen";
import { ObjectPage } from "./objectview";
import { OverviewPage } from "./overview";
import { handlePageKey } from "./page";
import { PlacePalette } from "./placepalette";
import { PlaceRow } from "./placerow";
import { QueryPage } from "./querypage";
import { QuestionBar } from "./questionbar";
import { SearchPalette } from "./searchpalette";
import { SettingsPage } from "./settingspage";
import { Splitter } from "./splitter";
import { StatusLine } from "./statusline";
import { SuggestionNotice } from "./suggestionnotice";
import { activeTab, changed, currentTarget, placeId, state, type State, type Tab, useStore } from "./store";
import { tabDomId, TabRow } from "./tabrow";
import { hhmmss } from "./text";
import { pageMenu } from "./tabmenu";
import { endWalk, noteArrival } from "./trail";
import { openMenuFor } from "./menu";
import { Explorer } from "./tree";
import { toggleExplorer } from "./windowactions";
import { VerifyPage } from "./verify";
import { ChangePage } from "./changepage";

export function App() {
  const appState = useStore();
  useEffect(listenToWindow, []);
  useLayoutEffect(noteArrival); // after every drawing: the explorer and Back follow what is open
  // What was chosen in an explorer that lies over the page is under it, so the explorer makes room.
  useEffect(() => {
    if (state.explorerOpen) toggleExplorer();
  }, [appState.active]);
  // An open details panel follows what the user is looking at.
  const detailsTarget = appState.detailsOpen ? placeId(currentTarget()) : null;
  useEffect(() => {
    if (state.detailsOpen) showDetailsOf(currentTarget());
  }, [detailsTarget]);
  return (
    <div class={layoutClasses(appState)} style={layoutProperties()}>
      <div class="strips">
        <LostContact appState={appState} />
        <EditorNotice appState={appState} />
        <SuggestionNotice appState={appState} />
      </div>
      <div class="main">
        <Explorer appState={appState} />
        {!explorerIsOverlay() && <Splitter />}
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
      {appState.palette?.kind === "search" && (
        <SearchPalette palette={appState.palette} appState={appState} />
      )}
      {appState.palette?.kind === "place" && <PlacePalette palette={appState.palette} />}
      {appState.palette?.kind === "command" && <CommandPalette palette={appState.palette} />}
    </div>
  );
}

function listenToWindow() {
  const listening = new AbortController();
  const { signal } = listening;
  window.addEventListener("keydown", handleKey, { capture: true, signal });
  window.addEventListener("keyup", handleKeyUp, { capture: true, signal });
  window.addEventListener("mouseup", handleMouseUp, { signal });
  window.addEventListener("blur", endWalk, { signal }); // a key let go elsewhere is not heard of
  window.addEventListener("contextmenu", keepBrowserMenuAway, { signal });
  window.addEventListener("resize", changed, { signal }); // the explorer's width has a limit
  return () => listening.abort();
}

/** The browser's own menu offers nothing that fits here, except in a field: cut, copy and paste. */
function keepBrowserMenuAway(event: MouseEvent) {
  if (!(event.target as Element).matches("input, textarea")) event.preventDefault();
}

function layoutClasses(appState: State): string {
  const classes = ["app"];
  if (appState.detailsOpen) classes.push(detailsAreOverlay() ? "details-over-page" : "details-beside-page");
  if (explorerIsOverlay()) classes.push("explorer-over-page");
  if (appState.explorerOpen) classes.push("explorer-open");
  return classes.join(" ");
}

/** Shown for as long as the program does not answer; it cannot be dismissed. */
function LostContact(props: { appState: State }) {
  const since = props.appState.contactLost;
  if (since === undefined) return null;
  if (props.appState.programEnded)
    return (
      <p class="lost-contact" role="alert">
        <b>Troth stopped at {hhmmss(since)}.</b> Open transactions are rolled back by their servers. Copy what
        you still need from here, close this window and start Troth again.
      </p>
    );
  return (
    <p class="lost-contact" role="alert">
      <b>No contact with the program since {hhmmss(since)}.</b> Everything here is from before and may be out
      of date. The window keeps trying.
    </p>
  );
}

function Page(props: { appState: State }) {
  const tab = activeTab();
  const name = tab ? { "aria-labelledby": tabDomId(tab) } : { "aria-label": "Start" };
  return (
    <div
      id="panel"
      class="panel"
      tabIndex={-1}
      role="tabpanel"
      {...name}
      onKeyDown={(event) => handlePageKey(event, event.currentTarget)}
      onContextMenu={(event) => {
        if (tab && !(event.target as Element).matches("input,textarea")) openMenuFor(event, pageMenu(tab));
      }}
      onFocusIn={() => {
        if (state.area === "content" && !state.explorerOpen) return;
        state.area = "content";
        state.explorerOpen = false; // it lay over the page that is in use now
        changed();
      }}
    >
      {tab ? <SafePage key={tab.id} tab={tab} /> : <NothingOpen appState={props.appState} />}
    </div>
  );
}

function SafePage(props: { tab: Tab }) {
  const [error, reset] = useErrorBoundary();
  if (error)
    return (
      <div role="alert" class="page">
        This page could not be displayed.{" "}
        <button class="btn" type="button" onClick={reset}>
          Try again
        </button>
      </div>
    );
  return <PageOf tab={props.tab} />;
}

function PageOf(props: { tab: Tab }) {
  const { tab } = props;
  switch (tab.kind) {
    case "object":
      return <ObjectPage tab={tab} />;
    case "overview":
      return <OverviewPage tab={tab} />;
    case "attention":
      return <AttentionPage appState={state} />;
    case "settings":
      return <SettingsPage appState={state} />;
    case "certificate":
      return <CertificatePage tab={tab} />;
    case "connection":
      return <ConnectionForm tab={tab} />;
    case "verify":
      return <VerifyPage tab={tab} />;
    case "query":
      return <QueryPage tab={tab} />;
    case "change":
      return <ChangePage tab={tab} />;
  }
}

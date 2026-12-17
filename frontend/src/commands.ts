// Every action by name, for the command palette (design §7: every action is
// reachable by keyboard), and the actions the window-wide keys share.
import { connNode, dbNode } from "./ids";
import { activate, closeTab, goToNextTab, keepTab } from "./opentabs";
import { activeTab, changed, currentTarget, objectTitle, state, type State, viewOf } from "./store";
import { goStep, reopenClosed } from "./reopen";
import { tabInFull } from "./tabtext";
import type { Environment } from "./types";
import { connect, disconnect, editConnection, newConnection, refreshServer } from "./connectionActions";
import { openDetails, openDetailsOf, openDetailsOfTab, openVerify } from "./lookupActions";
import { loadNames } from "./nameActions";
import { openObject, readObject, showView } from "./objectActions";
import { viewsOf } from "./tabrow";
import { chooseEnvironment } from "./environments";
import { openAttention, openOverview } from "./databaseActions";
import { reviewCertificate } from "./certificateActions";
import { refetchConnections } from "./heldViews";
import { qualifiedName } from "./text";
import { openPalette } from "./palettes";
import { focusSoon } from "./focus";
import { setSetting, themes } from "./settings";

export interface Command {
  id: string;
  title: string;
  hint?: string;
  run: () => void;
}

export function commands(appState: State): Command[] {
  const modifierKey = appState.info?.platform.modifier ?? "Ctrl";
  const out: Command[] = [
    { id: "search", title: "Search names", hint: `${modifierKey}+K`, run: () => openPalette("search") },
    { id: "new", title: "New connection", hint: `${modifierKey}+N`, run: newConnection },
    { id: "details", title: "Show or hide the details panel", hint: `${modifierKey}+I`, run: toggleDetails },
    { id: "tree", title: "Focus the explorer", hint: `${modifierKey}+1`, run: focusTree },
    { id: "panel", title: "Focus the open tab", hint: `${modifierKey}+2`, run: focusPanel },
    { id: "filter", title: "Find in the text, or filter the explorer", hint: `${modifierKey}+F`, run: find },
    { id: "refresh", title: "Refresh what is selected", hint: `${modifierKey}+R`, run: refreshCurrent },
    { id: "look", title: "What to look at", run: openAttention },
    { id: "close", title: "Close the tab", hint: `${modifierKey}+W`, run: () => closeTab(activeTab()) },
    { id: "next", title: "Next tab", hint: "Ctrl+PageDown", run: () => goToNextTab(1) },
    { id: "prev", title: "Previous tab", hint: "Ctrl+PageUp", run: () => goToNextTab(-1) },
    { id: "reopen", title: "Reopen the closed tab", hint: "Ctrl+Shift+T", run: reopenClosed },
    { id: "back", title: "Back", hint: "Alt+Left", run: () => goStep(-1) },
    { id: "forward", title: "Forward", hint: "Alt+Right", run: () => goStep(1) },
    { id: "list", title: "Reload the connection list (no reads)", run: () => void refetchConnections() },
  ];
  for (const theme of themes)
    out.push({
      id: "theme-" + theme.value,
      title: `Theme: ${theme.label.toLowerCase()}`,
      run: () => setSetting("theme", theme.value),
    });
  const tab = activeTab();
  if (tab?.kind === "object") {
    const title = objectTitle(tab);
    out.push(
      { id: "o-refresh", title: `Read ${title} again`, run: () => void readObject(tab) },
      ...viewsOf(tab).map(([view, label]) => ({
        id: "o-" + view,
        title: `${label} of ${title}`,
        run: () => void showView(tab, view),
      })),
      { id: "o-details", title: `Details of ${title}`, run: () => openDetailsOfTab() },
    );
    if (tab.isPreview) out.push({ id: "o-keep", title: "Keep this tab", run: () => keepTab(tab) });
    for (const fk of viewOf(tab)?.foreignKeys ?? []) {
      if (fk.to.state === "resolved") {
        out.push({
          id: "fk-" + fk.key.id,
          title: `Follow ${fk.name} to ${qualifiedName(fk.to.schema, fk.to.name)}`,
          run: () => void openObject(tab.profile, fk.to.key, fk.to.schema, fk.to.name),
        });
      }
    }
    for (const fk of viewOf(tab)?.referencedBy ?? []) {
      if (fk.from.state === "resolved") {
        out.push({
          id: "rb-" + fk.key.id,
          title: `Open referencing ${qualifiedName(fk.from.schema, fk.from.name)} (${fk.name})`,
          run: () => void openObject(tab.profile, fk.from.key, fk.from.schema, fk.from.name),
        });
      }
    }
  }
  for (const open of appState.tabs)
    out.push({ id: "tab-" + open.id, title: `Go to tab: ${tabInFull(open)}`, run: () => activate(open.id) });
  for (const connection of appState.conns) {
    const profileId = connection.profile.id,
      connectionLabel = connection.profile.label;
    if (connection.certificateChange)
      out.push({
        id: "cert-" + profileId,
        title: `Review the changed certificate of ${connectionLabel}`,
        run: () => reviewCertificate(profileId),
      });
    if (connection.transport !== "connected")
      out.push({
        id: "c-" + profileId,
        title: `${connection.transport === "disconnected" ? "Connect" : "Retry connecting"} ${connectionLabel}`,
        run: () => void connect(profileId),
      });
    else
      out.push({
        id: "d-" + profileId,
        title: `Disconnect ${connectionLabel}`,
        run: () => void disconnect(profileId),
      });
    out.push(
      {
        id: "r-" + profileId,
        title: `Read the server list again: ${connectionLabel}`,
        run: () => void refreshServer(profileId),
      },
      {
        id: "e-" + profileId,
        title: `Edit connection ${connectionLabel}`,
        run: () => editConnection(profileId),
      },
      { id: "i-" + profileId, title: `Details of ${connectionLabel}`, run: () => openDetailsOf(profileId) },
    );
    for (const database of connection.databases ?? []) {
      const databaseTitle = `${database.name} on ${connectionLabel}`;
      out.push(
        {
          id: `ln-${profileId}-${database.id}`,
          title: `Load names: ${databaseTitle}`,
          run: () => void loadNames(profileId, database.id),
        },
        {
          id: `ov-${profileId}-${database.id}`,
          title: `Overview of ${databaseTitle}`,
          run: () => openOverview(profileId, database.id),
        },
        {
          id: `ex-${profileId}-${database.id}`,
          title: `Show in explorer: ${databaseTitle}`,
          run: () => {
            state.expanded.add(connNode(profileId));
            state.selected = dbNode(profileId, database.id);
            state.area = "tree";
            changed();
            focusSoon(() => document.getElementById("tree"));
          },
        },
        {
          id: `vf-${profileId}-${database.id}`,
          title: `Verify: ${databaseTitle}`,
          run: () => void openVerify(profileId, database.id),
        },
        {
          id: `dt-${profileId}-${database.id}`,
          title: `Details of ${databaseTitle}`,
          run: () => openDetailsOf(profileId, database.id),
        },
      );
      for (const e of ["dev", "staging", "live", ""] as Environment[]) {
        if (e !== database.ownEnvironment)
          out.push({
            id: `env-${profileId}-${database.id}-${e}`,
            title: `Set environment of ${databaseTitle} to ${e || "the connection's"}`,
            run: () => chooseEnvironment({ profile: profileId, db: database.id }, e),
          });
      }
    }
  }
  return out;
}

export function matchScore(title: string, query: string): number {
  const lowerTitle = title.toLowerCase();
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  let score = 0;
  for (const w of words) {
    const i = lowerTitle.indexOf(w);
    if (i < 0) return -1;
    score += i;
  }
  return score;
}

export function focusTree() {
  document.getElementById("tree")?.focus();
}

export function focusPanel() {
  document.getElementById("panel")?.focus();
}

/** Shows every name again, and goes back to the rows. */
export function closeFilter() {
  state.filter = "";
  changed();
  focusTree();
}

/** Finds in the text that is open, or else filters the explorer. */
export function find() {
  const tab = activeTab();
  if (state.area !== "content" || tab?.kind !== "object" || tab.sub !== "source") return focusFilter();
  tab.find ??= "";
  changed();
  focusSoon(() => document.getElementById("find"));
}

export function focusFilter() {
  document.getElementById("filter")?.focus();
}

export function toggleDetails() {
  if (state.detailsOpen) {
    state.detailsOpen = false;
    changed();
    return;
  }
  openDetails();
}

export function refreshCurrent() {
  const tab = activeTab();
  if (state.area === "content" && tab?.kind === "object") {
    void readObject(tab);
    return;
  }
  const target = currentTarget();
  if (!target) {
    void refetchConnections();
    return;
  }
  if (target.db) void loadNames(target.profile, target.db);
  else void refreshServer(target.profile);
}

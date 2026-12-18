// Connection actions: connect, disconnect, and the connection form tab.
import { invoke, type Reply } from "./bridge";
import type { ConnectionView, Profile } from "./types";
import { connNode } from "./ids";
import { changed, conn, type ConnectionTab, isOpen, state } from "./store";
import { say, sayError } from "./messages";
import { activate, closeTab, focusPageSoon, openTab } from "./opentabs";
import { placeName } from "./places";
import { waitFor } from "./waits";
import { openAttention, openOverview } from "./databaseActions";
import { reviewCertificate } from "./certificateActions";
import { draftOf, profileOf } from "./connectionDraft";
import { askBeforeAllowingChanges } from "./access";
import { focusSoon } from "./focus";
import { freeSwatch } from "./connectionSwatch";
import { forgetConnection, refetchConnections, refetchWarnings } from "./heldViews";

/** Connects, or opens the form at the password when one is needed first, and says what went wrong. */
export async function connect(profileId: string) {
  const reply = await tryToConnect(profileId);
  if (reply?.error && conn(profileId)) sayError(reply.error, `connect:${profileId}`);
}

async function tryToConnect(profileId: string, password = ""): Promise<Reply<ConnectionView> | undefined> {
  if (conn(profileId)?.needsPassword && !password) {
    editConnection(profileId, "password");
    return undefined;
  }
  const place = { profile: profileId };
  const reply = await waitFor(
    `Connecting to ${placeName(place)}`,
    place,
    invoke<ConnectionView>("connect", { profile: profileId, password }),
  );
  await refetchConnections();
  if (!conn(profileId)) return reply; // deleted meanwhile
  if (reply.value) state.expanded.add(connNode(profileId));
  changed();
  sayWhatNeedsDeciding(profileId);
  return reply;
}

/** An answer never opens a page by itself: the user may be at work in another one by now. */
function sayWhatNeedsDeciding(profileId: string) {
  const connection = conn(profileId);
  if (!connection) return;
  const { label } = connection.profile;
  const about = `decide:${profileId}`;
  if (connection.certificateChange) {
    say(`${label} presents another certificate than the one remembered. No login was sent.`, {
      tone: "warn",
      about,
      stay: true,
      action: { label: "Review…", run: () => reviewCertificate(profileId) },
    });
  } else if (connection.needsReview) {
    const names = (connection.databases ?? []).filter((database) => database.identity === "changed");
    const review = () => (names.length === 1 ? openOverview(profileId, names[0].id) : openAttention());
    say(
      `On ${label}, ${names.map((database) => database.name).join(", ")} ${names.length === 1 ? "is not the database" : "are not the databases"} seen before.`,
      {
        tone: "warn",
        about,
        stay: true,
        action: { label: "Review…", run: review },
      },
    );
  }
}

export async function disconnect(profileId: string) {
  clearPassword(profileId);
  const place = { profile: profileId };
  const reply = await waitFor(
    `Disconnecting ${placeName(place)}`,
    place,
    invoke("disconnect", { profile: profileId }),
  );
  if (reply.error) sayError(reply.error, `connect:${profileId}`);
  await refetchConnections();
}

/** Forgets a password typed in the connection's form, if the form is open. */
function clearPassword(profileId: string) {
  for (const tab of state.tabs) if (tab.kind === "connection" && tab.profile === profileId) tab.password = "";
  changed();
}

/** Reads the server's properties and its database list again. */
export async function refreshServer(profileId: string) {
  const place = { profile: profileId };
  const reply = await waitFor(
    `Reading the server list of ${placeName(place)}`,
    place,
    invoke<ConnectionView>("refreshServer", { profile: profileId }),
  );
  if (reply.error) sayError(reply.error, `connect:${profileId}`);
  await refetchConnections();
}

/** The id of the tab for a connection that is not saved yet. There is only one. */
const NEW = "conn:new";

export function newConnection() {
  openNew({
    id: "",
    label: "",
    ...freeSwatch("", state.conns),
    engine: "sqlserver",
    host: "127.0.0.1",
    port: 1433,
    tlsPolicy: "pin-first-use",
    user: "",
  });
}

function openNew(profile: Profile) {
  if (state.tabs.some((tab) => tab.id === NEW)) return activate(NEW);
  openTab({
    id: NEW,
    kind: "connection",
    draft: draftOf(profile),
    password: "",
    savePassword: false,
    busy: false,
    confirmDelete: false,
    focus: "host",
    swatchChosen: false,
  });
}

/** Starts a new connection from an existing one. Its password and its certificate stay with that one. */
export function duplicateConnection(profile: Profile) {
  if (state.tabs.some((tab) => tab.id === NEW)) {
    activate(NEW);
    return say("A new connection is open already. Save it or close it first.", { tone: "warn" });
  }
  const label = `${profile.label} copy`;
  openNew({ ...profile, id: "", label, pinnedCert: undefined, ...freeSwatch(label, state.conns) });
}

/** Opens the form of a saved connection, optionally at its password. */
export function editConnection(profileId: string, focus?: "password") {
  const connection = conn(profileId);
  if (!connection) return;
  const { profile } = connection;
  const id = "conn:" + profile.id;
  const open = state.tabs.find((tab) => tab.id === id) as ConnectionTab | undefined;
  if (open) {
    open.focus = focus;
    activate(id);
    return;
  }
  openTab({
    id,
    kind: "connection",
    profile: profile.id,
    draft: draftOf(profile),
    password: "",
    savePassword: false,
    busy: false,
    confirmDelete: false,
    focus,
    swatchChosen: true,
  });
}

/** Saves the form, and then connects if asked. Asks first if a read-only connection would allow changes. */
export function saveConnection(tab: ConnectionTab, andConnect: boolean) {
  const saved = tab.profile ? conn(tab.profile)?.profile : undefined;
  askBeforeAllowingChanges(
    {
      name: saved?.label ?? "",
      wasReadOnly: !!saved && !saved.allowChanges, // a new connection is as it was made
      isReadOnly: !tab.draft.allowChanges,
      stillOpen: () => isOpen(tab),
    },
    () => void save(tab, andConnect),
  );
}

/** The typed password does not outlive a success. */
async function save(tab: ConnectionTab, andConnect: boolean) {
  tab.busy = true;
  tab.error = undefined;
  changed();
  // What is being saved. The form stays open for typing meanwhile, and anything
  // typed from here on belongs to the next save, never to this connection.
  const { password: typedPassword, draft: submitted } = tab;
  const submittedText = JSON.stringify(submitted);
  const reply = await invoke<ConnectionView>("saveConnection", {
    input: {
      profile: profileOf(tab.draft),
      password: tab.password,
      savePassword: tab.savePassword,
    },
  });
  const saved = reply.value?.profile;
  if (!saved?.id) {
    tab.busy = false;
    tab.error = reply.error ?? "Not saved.";
    changed();
    return;
  }
  // Saved. An error beside it is about the password only.
  if (tab.password === typedPassword) tab.password = "";
  await refetchConnections(); // first, so the tab never names a connection the list lacks
  tab.busy = false;
  changed();
  if (!isOpen(tab)) return; // closed meanwhile
  if (!tab.profile) {
    if (state.active === tab.id) state.active = "conn:" + saved.id;
    tab.id = "conn:" + saved.id;
    tab.profile = saved.id;
  }
  const editedMeanwhile = JSON.stringify(tab.draft) !== submittedText;
  tab.draft = editedMeanwhile ? { ...tab.draft, id: saved.id } : draftOf(saved);
  tab.error = reply.error;
  state.selected = connNode(saved.id);
  changed();
  if (andConnect && !reply.error) await connectFromTab(tab, typedPassword);
}

/** Connects with the typed password, which comes back into the form only if that failed. */
export async function connectFromTab(tab: ConnectionTab, typedPassword = tab.password) {
  if (!tab.profile) return;
  tab.busy = true;
  tab.error = undefined;
  if (tab.password === typedPassword) tab.password = "";
  changed();
  const reply = await tryToConnect(tab.profile, typedPassword);
  tab.busy = false;
  tab.error = reply?.error;
  // The form shows it, but only to somebody who is still here.
  if (reply?.error && state.active !== tab.id) sayError(reply.error, `connect:${tab.profile}`);
  const connected = reply?.value?.transport === "connected" && !reply.error;
  if (!connected && isOpen(tab) && !tab.password) tab.password = typedPassword;
  changed();
}

export async function deleteConnection(tab: ConnectionTab) {
  if (!tab.profile) {
    closeTab(tab);
    return;
  }
  if (!tab.confirmDelete) {
    tab.confirmDelete = true;
    changed();
    focusSoon(() => document.getElementById("keep-connection"));
    return;
  }
  const reply = await invoke("deleteConnection", { profile: tab.profile });
  if (reply.error) {
    tab.error = reply.error;
    tab.confirmDelete = false;
    changed();
  } else forgetConnection(tab.profile);
  await Promise.all([refetchConnections(), refetchWarnings()]);
  // Deleted, but with a problem: the form that would show it is gone.
  if (reply.error && !isOpen(tab)) sayError(reply.error);
}

export function keepConnection(tab: ConnectionTab) {
  tab.confirmDelete = false;
  changed();
  focusPageSoon();
}

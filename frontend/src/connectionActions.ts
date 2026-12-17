// Connection actions: connect, disconnect, and the connection form tab.
import { invoke, type Reply } from "./bridge";
import type { ConnectionView, Profile } from "./types";
import { connNode } from "./ids";
import { activate, changed, closeTab, conn, type ConnectionTab, isOpen, state } from "./store";
import { say, sayError } from "./messages";
import { placeName } from "./places";
import { waitFor } from "./waits";
import { openChangedDatabases } from "./databaseActions";
import { reviewCertificate } from "./certificateActions";
import { freeSwatch } from "./connectionSwatch";
import { forgetConnection, refetchConnections, refetchWarnings } from "./heldViews";

/** Connects, or opens the form at the password when one is needed first. */
export async function connect(profileId: string, password = ""): Promise<Reply<ConnectionView> | undefined> {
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
  if (reply.error) sayError(reply.error, `connect:${profileId}`);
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
    say(
      `On ${label}, ${names.map((database) => database.name).join(", ")} ${names.length === 1 ? "is not the database" : "are not the databases"} seen before.`,
      {
        tone: "warn",
        about,
        stay: true,
        action: { label: "Review…", run: () => openChangedDatabases(profileId) },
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

export function newConnection() {
  const id = "conn:new";
  if (!state.tabs.find((t) => t.id === id)) {
    const draft: Profile = {
      id: "",
      label: "",
      ...freeSwatch("", state.conns),
      engine: "sqlserver",
      host: "127.0.0.1",
      port: 1433,
      tlsName: "",
      tlsPolicy: "pin-first-use",
      user: "",
    };
    state.tabs.push({
      id,
      kind: "connection",
      draft,
      password: "",
      savePassword: false,
      namedDatabases: [],
      busy: false,
      confirmDelete: false,
      focus: "label",
      swatchChosen: false,
    });
  }
  activate(id);
}

/** Opens the form of a saved connection, optionally at its password. */
export function editConnection(profileId: string, focus?: "password") {
  const connection = conn(profileId);
  if (!connection) return;
  const tab = connectionTab(connection);
  tab.certificate = undefined;
  tab.focus = focus;
  activate(tab.id);
}

/** The tab of a saved connection, opened if there is none. */
function connectionTab(connection: ConnectionView): ConnectionTab {
  const { profile } = connection;
  const id = "conn:" + profile.id;
  const existing = state.tabs.find((tab) => tab.id === id);
  if (existing) return existing as ConnectionTab;
  const tab: ConnectionTab = {
    id,
    kind: "connection",
    profile: profile.id,
    draft: { ...profile },
    password: "",
    savePassword: false,
    namedDatabases: [...(profile.namedDatabases ?? [])],
    busy: false,
    confirmDelete: false,
    swatchChosen: true,
  };
  state.tabs.push(tab);
  return tab;
}

/** The databases named by hand, exactly as typed: a name can contain commas and spaces. */
export function typedDatabaseNames(tab: ConnectionTab): string[] {
  const names = tab.namedDatabases.filter((name) => name.trim() !== "");
  return [...new Set(names)];
}

/** The typed port, or 0, which the core refuses, for anything that is not a number. */
function portNumber(tab: ConnectionTab): number {
  const typed = String(tab.draft.port).trim(); // the field puts text in the draft
  return /^\d{1,5}$/.test(typed) ? Number(typed) : 0;
}

/** Saves the form, and then connects if asked. The typed password does not outlive a success. */
export async function saveConnection(tab: ConnectionTab, andConnect: boolean) {
  tab.busy = true;
  tab.error = undefined;
  changed();
  // What is being saved. The form stays open for typing meanwhile, and anything
  // typed from here on belongs to the next save, never to this connection.
  const { password: typedPassword, draft: submitted } = tab;
  const submittedText = JSON.stringify(submitted);
  const reply = await invoke<ConnectionView>("saveConnection", {
    input: {
      profile: { ...tab.draft, port: portNumber(tab), namedDatabases: typedDatabaseNames(tab) },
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
  tab.draft = editedMeanwhile ? { ...tab.draft, id: saved.id } : { ...saved };
  tab.error = reply.error;
  state.selected = connNode(saved.id);
  changed();
  if (andConnect && !reply.error) await connectFromTab(tab, typedPassword);
}

/** Connects with the typed password, which comes back into the form only if that failed. */
export async function connectFromTab(tab: ConnectionTab, typedPassword = tab.password) {
  if (!tab.profile) {
    await saveConnection(tab, true);
    return;
  }
  tab.busy = true;
  tab.error = undefined;
  if (tab.password === typedPassword) tab.password = "";
  changed();
  const reply = await connect(tab.profile, typedPassword);
  tab.busy = false;
  tab.error = reply?.error;
  const connected = reply?.value?.transport === "connected" && !reply.error;
  if (!connected && isOpen(tab) && !tab.password) tab.password = typedPassword;
  changed();
}

export async function deleteConnection(tab: ConnectionTab) {
  if (!tab.profile) {
    closeTab(tab.id);
    return;
  }
  if (!tab.confirmDelete) {
    tab.confirmDelete = true;
    changed();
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

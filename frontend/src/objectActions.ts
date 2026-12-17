// Object tab actions: open an object, read it again, and its views.
import { invoke } from "./bridge";
import type { ObjectKey, ObjectView, SourceView } from "./types";
import { keyId } from "./ids";
import {
  changed,
  isOpen,
  objectTitle,
  type ObjectTab,
  type ObjectViewName,
  state,
  tabPlace,
  viewOf,
} from "./store";
import { activate, keepTab, openTab } from "./opentabs";
import { placeName } from "./places";
import { waitFor } from "./waits";
import { refetchObject } from "./heldViews";
import { qualifiedName } from "./text";

export interface OpenOptions {
  /** Opens a tab that stays, and not a preview. */
  keep?: boolean;
  view?: ObjectViewName;
  /** Where in the row of tabs. At the end when not given. */
  at?: number;
}

const tabId = (profileId: string, key: ObjectKey) => "obj:" + profileId + ":" + keyId(key);

/** The classes that are their definition and little else, so they open on it. */
const opensOnSource = ["procedure", "function", "db-trigger"];

/** Opens an object in a tab, under the name the caller shows for it. */
export async function openObject(
  profileId: string,
  key: ObjectKey,
  schema: string | undefined,
  name: string | undefined,
  options: OpenOptions = {},
) {
  const id = tabId(profileId, key);
  const open = state.tabs.find((tab) => tab.id === id) as ObjectTab | undefined;
  if (open) {
    if (options.keep) keepTab(open);
    activate(id);
    if (options.view) await showView(open, options.view);
    return;
  }
  const tab: ObjectTab = {
    id,
    kind: "object",
    isPreview: !options.keep,
    profile: profileId,
    key,
    schema: schema ?? "",
    name: name ?? "",
    openedAs: qualifiedName(schema, name),
    sub: options.view ?? (opensOnSource.includes(key.class) ? "source" : "structure"),
    busy: true,
  };
  openTab(tab, options.at);
  await readObject(tab);
}

/** Reads the object from the database again, and its source if that is on view. */
export async function readObject(tab: ObjectTab) {
  tab.busy = true;
  tab.error = undefined;
  changed();
  const reply = await waitFor(
    `Reading ${objectTitle(tab)}, ${placeName(tabPlace(tab)!)}`,
    tabPlace(tab),
    invoke<ObjectView>("openObject", { profile: tab.profile, key: tab.key }),
  );
  tab.busy = false;
  tab.error = reply.error;
  changed();
  if (!isOpen(tab)) return; // closed meanwhile: ask for nothing more
  await refetchObject(tab);
  // Generated DDL came with the object; stored text is read separately.
  if (isOpen(tab) && tab.sub === "source" && !viewOf(tab)?.source?.generated) await readSource(tab);
}

/** Shows a view of an object. Its source is read if none is held yet. */
export async function showView(tab: ObjectTab, view: ObjectViewName) {
  tab.sub = view;
  changed();
  if (view === "source" && !viewOf(tab)?.source && !tab.sourceBusy && !tab.busy) await readSource(tab);
}

/** Reads the source from the database again. Only ever at the user's request. */
export async function readSource(tab: ObjectTab) {
  tab.sourceBusy = true;
  tab.sourceError = undefined;
  changed();
  const reply = await waitFor(
    `Reading the definition of ${objectTitle(tab)}, ${placeName(tabPlace(tab)!)}`,
    tabPlace(tab),
    invoke<SourceView>("source", { profile: tab.profile, key: tab.key }),
  );
  if (isOpen(tab)) await refetchObject(tab); // the core now holds the source with the object
  tab.sourceBusy = false;
  // A read the core refused leaves nothing held, so its reason is only in the reply.
  tab.sourceError = reply.error ?? (viewOf(tab)?.source ? undefined : reply.value?.unit.error);
  changed();
}

/** Whether the server stores no text of this object, so that Troth writes the statement itself. */
export const isGenerated = (tab: ObjectTab) =>
  viewOf(tab)?.source?.generated ?? ["table", "synonym", "sequence"].includes(tab.key.class);

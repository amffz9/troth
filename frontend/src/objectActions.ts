// Object tab actions: open an object, read it again, and its source view.
import { invoke } from "./bridge";
import type { ObjectKey, ObjectView, SourceView } from "./types";
import { keyId } from "./ids";
import { activate, changed, isOpen, type ObjectTab, state, tabPlace } from "./store";
import { placeName } from "./places";
import { waitFor } from "./waits";
import { refetchObject } from "./heldViews";
import { qualifiedName } from "./text";

/** Opens an object in a tab, under the name the caller shows for it. */
export async function openObject(
  profileId: string,
  key: ObjectKey,
  schema: string | undefined,
  name: string | undefined,
) {
  const id = "obj:" + profileId + ":" + keyId(key);
  if (state.tabs.some((tab) => tab.id === id)) {
    activate(id);
    return;
  }
  const title = qualifiedName(schema, name);
  const tab: ObjectTab = {
    id,
    kind: "object",
    profile: profileId,
    key,
    schema: schema ?? "",
    title,
    openedAs: title,
    sub: "structure",
    busy: true,
  };
  state.tabs.push(tab);
  activate(id);
  await readObject(tab);
}

/** Reads the object from the database again, and its source if that is on view. */
export async function readObject(tab: ObjectTab) {
  tab.busy = true;
  tab.error = undefined;
  changed();
  const reply = await waitFor(
    `Reading ${tab.title}, ${placeName(tabPlace(tab)!)}`,
    tabPlace(tab),
    invoke<ObjectView>("openObject", { profile: tab.profile, key: tab.key }),
  );
  tab.busy = false;
  tab.error = reply.error;
  changed();
  if (!isOpen(tab)) return; // closed meanwhile: ask for nothing more
  await refetchObject(tab);
  // Generated DDL came with the object; stored text is read separately.
  if (isOpen(tab) && tab.sub === "source" && !tab.view?.source?.generated) await readSource(tab);
}

/** Shows the source held for the object, and reads it if there is none yet. */
export async function showSource(tab: ObjectTab) {
  tab.sub = "source";
  changed();
  if (!tab.view?.source && !tab.sourceBusy) await readSource(tab);
}

/** Reads the source from the database again. Only ever at the user's request. */
export async function readSource(tab: ObjectTab) {
  tab.sourceBusy = true;
  tab.sourceError = undefined;
  changed();
  const reply = await waitFor(
    `Reading the definition of ${tab.title}, ${placeName(tabPlace(tab)!)}`,
    tabPlace(tab),
    invoke<SourceView>("source", { profile: tab.profile, key: tab.key }),
  );
  if (isOpen(tab)) await refetchObject(tab); // the core now holds the source with the object
  tab.sourceBusy = false;
  // A read the core refused leaves nothing held, so its reason is only in the reply.
  tab.sourceError = reply.error ?? (tab.view?.source ? undefined : reply.value?.unit.error);
  changed();
}

export function showStructure(tab: ObjectTab) {
  tab.sub = "structure";
  changed();
}

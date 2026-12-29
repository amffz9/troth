// Editors: the folders an editor asked to use, the approved ones and what
// each is bound to. The program decides everything (internal/editor/lsp);
// the window asks it and shows the answer. Every approval is one of these
// calls, made by the user here; nothing an editor sends can approve anything.
import { invoke, invokeHeld } from "./bridge";
import { refetchNames } from "./heldViews";
import { say, sayError } from "./messages";
import { openObject } from "./objectActions";
import { placeName } from "./places";
import { newQuery } from "./queryActions";
import { changed, conn, heldNames, state } from "./store";
import type {
  EditorGrant,
  EditorMissing,
  EditorOpen,
  EditorPath,
  EditorRequest,
  EditorsView,
  EditorTarget,
} from "./types";
import { waitFor } from "./waits";
import { openSettings } from "./windowactions";

/** Counts fetches, so that an older answer never replaces a newer one. */
let fetches = 0;

/** Asks the program for the requests and grants of editors. */
export async function refetchEditors() {
  const round = ++fetches;
  const reply = await invokeHeld<EditorsView>("editors");
  if (round !== fetches || reply.noAnswer) return; // the banner says that the program did not answer
  state.editors = reply.error ? { error: reply.error } : { view: reply.value };
  changed();
}

/** Looks which files and folders of a grant are gone; undefined when there is no answer, which is no news. */
export async function missingPaths(root: string): Promise<EditorMissing | undefined> {
  return (await invoke<EditorMissing>("missingEditorPaths", { root })).value;
}

export const requestsOf = (view: EditorsView | undefined): EditorRequest[] => view?.requests ?? [];
export const grantsOf = (view: EditorsView | undefined): EditorGrant[] => view?.grants ?? [];

/** The change being made. The next waits for it, so that quick clicks arrive in their order. */
let changing: Promise<unknown> = Promise.resolve();

/** Makes one change, says why it was refused if it was, and fetches the list again. */
function change(what: string, method: string, args: Record<string, unknown>): Promise<boolean> {
  const done = changing.then(async () => {
    const reply = await waitFor(what, undefined, invoke<unknown>(method, args));
    await refetchEditors();
    if (reply.error) sayError(reply.error, "editors");
    return !reply.error;
  });
  changing = done.catch(() => undefined);
  return done;
}

/** Says what a change did, with the way back. */
const sayDone = (text: string, undo: () => Promise<unknown>) =>
  say(text, { about: "editors", action: { label: "Undo", run: () => void undo() } });

/** The words for a target: "connection / database", and its further databases. */
export function targetWords(target: EditorTarget): string {
  const words = placeName({ profile: target.profile, db: target.database });
  const also = (target.also ?? []).map((db) => databaseName(target.profile, db));
  return also.length ? `${words}, also ${also.join(", ")}` : words;
}

function databaseName(profile: string, db: string): string {
  return conn(profile)?.databases?.find((one) => one.id === db)?.name ?? "a database Troth no longer has";
}

/** Names files and folders: the first few, then how many more. */
export function pathWords(paths: EditorPath[]): string {
  const names = paths.map(({ path }) => (path === "." ? "the whole folder" : path));
  return names.length > 3 ? `${names.slice(0, 2).join(", ")} and ${names.length - 2} more` : names.join(", ");
}

/** What the editor asked, in a sentence. */
export function requestWords(request: EditorRequest): string {
  return request.paths?.length
    ? `${request.client || "An editor"} wants a database for ${pathWords(request.paths)} in ${request.rootLabel}.`
    : `${request.client || "An editor"} wants to use Troth for ${request.rootLabel}.`;
}

export async function approveRequest(request: EditorRequest, target: EditorTarget) {
  const approved = await change("Approving the folder", "approveEditorRequest", {
    request: request.id,
    target,
    // The rule file this window showed; another one sent since is not approved unseen.
    rules: request.rules?.fingerprint ?? "",
  });
  if (approved)
    say(
      request.paths?.length
        ? `${pathWords(request.paths)} in ${request.rootLabel}: names now come from ${targetWords(target)}.`
        : `${request.rootLabel} gets names from ${targetWords(target)}.`,
      { about: "editors" },
    );
}

export async function dismissRequest(request: EditorRequest) {
  await change("Dismissing the request", "dismissEditorRequest", { request: request.id });
}

export async function revokeGrant(grant: EditorGrant) {
  if (await change("Removing the folder", "revokeEditorGrant", { root: grant.root }))
    say(`Editors no longer get names for ${grant.rootLabel}.`, { about: "editors" });
}

/** Gives an approved folder another database, or other further ones. */
export async function setTarget(grant: EditorGrant, target: EditorTarget): Promise<boolean> {
  const { root, rootLabel, target: before } = grant;
  const give = (to: EditorTarget) =>
    change("Changing the folder's databases", "setEditorTarget", { root, target: to });
  const done = await give(target);
  if (done) sayDone(`${rootLabel} gets names from ${targetWords(target)}.`, () => give(before));
  return done;
}

/** Gives an alias of the rule file a database, or with null none. */
export async function setAlias(
  grant: EditorGrant,
  alias: string,
  target: EditorTarget | null,
): Promise<boolean> {
  const before = grant.aliases?.[alias] ?? null;
  const give = (to: EditorTarget | null) =>
    change("Changing the alias", "setEditorAlias", { root: grant.root, alias, target: to });
  const done = await give(target);
  const now = target ? `is ${targetWords(target)}` : "has no database";
  if (done) sayDone(`The alias ${alias} ${now} now.`, () => give(before));
  return done;
}

/** Gives a file or folder a database of its own, or with null takes that away. */
export async function setPath(
  grant: EditorGrant,
  path: EditorPath,
  target: EditorTarget | null,
): Promise<boolean> {
  const before = (path.folder ? grant.folders : grant.overrides)?.[path.path] ?? null;
  const give = (to: EditorTarget | null) =>
    change("Changing its database", "setEditorPaths", { root: grant.root, paths: [path], target: to });
  const done = await give(target);
  const now = target ? `gets names from ${targetWords(target)}` : "has no database of its own now";
  if (done) sayDone(`${pathWords([path])} ${now}.`, () => give(before));
  return done;
}

/** Replaces the further databases that the editor's menu may offer for a folder. */
export async function setChoices(grant: EditorGrant, choices: EditorTarget[]) {
  const before = grant.choices ?? [];
  const offer = (some: EditorTarget[]) =>
    change("Changing the editor's menu", "setEditorChoices", { root: grant.root, choices: some });
  const done = await offer(choices);
  if (done) sayDone(`The editor's menu for ${grant.rootLabel} has changed.`, () => offer(before));
}

export async function reviewRules(grant: EditorGrant) {
  if (!grant.changed) return;
  const done = await change("Accepting the new rules", "reviewEditorRules", {
    root: grant.root,
    fingerprint: grant.changed.rules.fingerprint,
  });
  if (done) say(`The new rules of ${grant.rootLabel} are in use.`, { about: "editors" });
}

/** Opens the settings at the section about editors. */
export function openEditorSettings() {
  openSettings();
  requestAnimationFrame(() => {
    const section = document.getElementById("editors");
    section?.scrollIntoView({ block: "start" });
    (section?.querySelector<HTMLElement>(".picker-button") ?? section)?.focus();
  });
}

// ---- what an editor asks the window to show ---------------------------------------

/** Shows what an editor asked for: an object, or a statement in a new query that nothing runs. */
export async function showFromEditor(open: EditorOpen) {
  const editor = open.client || "An editor";
  if (open.kind === "request") {
    // The user chose Connect Folder in the editor: show where it is approved.
    await refetchEditors();
    openEditorSettings();
    return;
  }
  if (open.kind === "preview" && open.preview) {
    newQuery({ profile: open.profile, db: open.database }, open.preview.text);
    const reasons = (open.preview.reasons ?? []).join(" ");
    say(`${editor} sent this statement from ${open.preview.file}. Nothing was run. ${reasons}`.trim(), {
      about: "editors",
      stay: true,
    });
    return;
  }
  if (!heldNames(open.profile, open.database)) await refetchNames(open.profile, open.database);
  const wanted = (one: { schema: string; name: string }) =>
    one.schema === open.schema && one.name === open.name;
  const row = heldNames(open.profile, open.database)?.objects?.find(({ object }) => wanted(object));
  const where = placeName({ profile: open.profile, db: open.database });
  if (!row) {
    say(
      `${editor} asked to show ${[open.schema, open.name].filter(Boolean).join(".")} in ${where}, which Troth does not hold.`,
      {
        tone: "bad",
        about: "editors",
      },
    );
    return;
  }
  await openObject(open.profile, row.object.key, row.object.schema, row.object.name, { keep: true });
}

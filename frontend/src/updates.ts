// Whether a newer Troth exists. The program asks the releases page; this is its
// only call beyond the user's databases, so it is made once a day at most, only
// while the setting is on, and never by the demo.
import { invoke } from "./bridge";
import { say, sayError } from "./messages";
import { load, save } from "./storage";
import { changed, state } from "./store";
import type { UpdateStatus } from "./types";

const CHECKED_AT = "updateCheckedAt";
const A_DAY = 24 * 60 * 60 * 1000;

/** Checks at the start of the window, unless a check in the last day already answered. */
export function checkForUpdateDaily() {
  if (!state.settings.checkUpdates || state.info?.demo) return;
  const last = load(CHECKED_AT);
  if (typeof last === "number" && Date.now() - last < A_DAY) return;
  void checkForUpdate(false);
}

/**
 * Asks once. A check the user asked for says what it found and why it failed;
 * one that Troth made by itself only speaks up about a newer version, because
 * a computer without the internet is nothing to report.
 */
export async function checkForUpdate(byHand: boolean) {
  if (state.update.checking) return;
  state.update = { ...state.update, checking: true, problem: undefined };
  changed();
  const reply = await invoke<UpdateStatus>("checkForUpdate");
  const status = reply.value ?? state.update.status;
  const problem = byHand && !reply.value ? reply.error || "The program did not answer." : undefined;
  state.update = { status, checking: false, problem };
  changed();
  if (!reply.value) return;
  save(CHECKED_AT, Date.now());
  if (reply.value.newer && !byHand)
    say(`Troth ${reply.value.latest} is available.`, {
      tone: "ok",
      about: "update",
      stay: true,
      action: { label: "Open the releases page", run: () => void openReleasePage() },
    });
}

/** Shows the releases page in the user's browser. */
export async function openReleasePage() {
  const reply = await invoke<null>("openReleasePage");
  if (reply.error) sayError(reply.error, "update");
}

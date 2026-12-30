// Contact with the program. The window hears of changes only by asking for
// events, so if asking fails, everything on screen may be old. While there is
// no contact the window says so in a banner, shows no "read" mark (see
// isUnconfirmed in store.ts) and keeps trying; when the program answers again,
// everything is fetched anew before the banner goes.
import { invoke, onNoAnswer, pollEvents } from "./bridge";
import { refetchEditors, showFromEditor } from "./editorActions";
import { applyEvents, refetchEverything } from "./heldViews";
import { refetchMCP } from "./mcpActions";
import { askToCloseWindow } from "./opentabs";
import { restoreQueries } from "./savedQueries";
import { changed, state } from "./store";
import type { NumberedEvent, WantedOpen } from "./types";

/**
 * An event number no program has reached. Asking for events after it gets an
 * immediate "start over" reply (Bridge.Events), which tells the window that
 * the program answers and where its event numbers stand.
 */
const START_OVER = Number.MAX_SAFE_INTEGER;

const RETRY_AFTER = 1_000;

/** Counts losses and recoveries, so a recovery cut short by a new loss ends nothing. */
let contactRound = 0;

/** Ends the event poll in progress. */
let abandonPoll = () => {};

/** Starts listening and, through the first "start over" reply, loads everything. */
export function start() {
  onNoAnswer(contactLost);
  window.addEventListener("focus", () => {
    void invoke("focusGained");
  });
  void listenForever();
}

async function listenForever() {
  let since = START_OVER;
  for (;;) {
    const poll = new AbortController();
    abandonPoll = () => poll.abort();
    try {
      const batch = await pollEvents(since, poll.signal);
      if (batch.programEnded) {
        state.programEnded = true;
        contactLost();
        return;
      }
      since = batch.seq;
      let isLoaded = Promise.resolve();
      if (batch.reset) isLoaded = startOver();
      else applyEvents((batch.events ?? []).filter(isOfCore));
      const closing = batch.events?.findLast((event) => event.closing);
      if (closing) void askToCloseWindow(!!closing.ends);
      if (batch.events?.some(({ mcp }) => mcp)) void refetchMCP();
      if (batch.events?.some(({ editors }) => editors)) void refetchEditors();
      const { opens } = batch;
      if (opens?.length) void isLoaded.then(() => showWanted(opens));
    } catch {
      contactLost();
      since = START_OVER;
      await new Promise((resolve) => setTimeout(resolve, RETRY_AFTER));
    }
  }
}

/** Events of the program around the core, such as the MCP switch, concern no held view of the core. */
const isOfCore = (event: NumberedEvent) => !event.closing && !event.mcp && !event.editors && !event.opens;

/** The numbers of what was shown already: until the program hears of it, it sends them again. */
const shownOpens = new Set<number>();

/** Shows what editors asked for, each once. Without contact it is left for the batch that comes after. */
async function showWanted(wanted: WantedOpen[]) {
  for (const { id, open } of wanted) {
    if (state.contactLost !== undefined) return;
    if (!shownOpens.has(id)) {
      shownOpens.add(id);
      await showFromEditor(open);
    }
    void invoke("tookEditorOpen", { id });
  }
}

/** Called for every call and poll the program did not answer. */
function contactLost() {
  contactRound++;
  state.contactLost ??= new Date().toISOString();
  changed();
  abandonPoll(); // the poll starts over, and its first answer begins the recovery
}

async function startOver() {
  const round = ++contactRound;
  await refetchEverything();
  void refetchMCP();
  void refetchEditors();
  await restoreQueries(); // the first time only, once the connections are known
  if (round !== contactRound) return; // contact was lost again meanwhile
  state.contactLost = undefined;
  changed();
}

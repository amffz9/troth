// Troth goes on in the background when its window closes (background.go). The
// first time, that is said before the window closes, with the way to have it
// otherwise; later the window just closes. The program keeps these choices, for
// it acts on them when no window is open.
import { invoke, type Reply } from "./bridge";
import { sayError } from "./messages";
import { ask } from "./questions";
import { changed, state } from "./store";
import { load, save } from "./storage";
import type { BackgroundChoices } from "./types";

const STORED_AS = "knows-background";

/** Whether the user was told. Asking to close a second time, over the question, also counts. */
export const knowsBackground = () => load(STORED_AS) === true || state.question?.title === TITLE;

const TITLE = "Troth keeps running when you close this window";

export function explainBackground(closeWindow: () => void) {
  void invoke("holdWindow"); // or the program would close the window under the question
  const answered = () => {
    save(STORED_AS, true);
    closeWindow();
  };
  ask({
    title: TITLE,
    text: `Connections stay open, and editors and assistants keep their names. ${whereIcon()} Its menu quits Troth.`,
    safe: "Keep Troth running",
    runSafe: answered,
    answer: {
      label: "Quit now and always",
      run: () => {
        void setStaysRunning(false).then((isSaved) => {
          if (isSaved) answered(); // else the window stays, and says why
        });
      },
    },
    stillOpen: () => true,
  });
}

/** Where the program's icon is on this system, in a sentence. */
export function whereIcon(): string {
  switch (state.info?.platform.os) {
    case "windows":
      return "Troth's icon is by the clock; Windows puts it behind the ^ arrow until you drag it out.";
    case "darwin":
      return "Troth's icon is in the menu bar.";
    default:
      return "Troth's icon is in the panel, if your desktop shows such icons; starting Troth again also opens its window.";
  }
}

export const setStaysRunning = (on: boolean) => choose("setStaysRunning", on);
export const setStartsAtSignIn = (on: boolean) => choose("setStartsAtSignIn", on);

async function choose(method: string, on: boolean): Promise<boolean> {
  const reply: Reply<BackgroundChoices> = await invoke<BackgroundChoices>(method, { on });
  if (reply.value) state.background = reply.value;
  if (reply.error) sayError(reply.error, "background");
  changed();
  return !reply.error;
}

/** Takes what the program says, and hands over what an older Troth had this window keep. */
export function takeBackground(choices: BackgroundChoices) {
  state.background = choices;
  if (!choices.staysRunningChosen && endedWithWindowBefore()) void setStaysRunning(false);
}

/** Whether the user had chosen, among the window's own settings, that closing the window quits Troth. */
function endedWithWindowBefore(): boolean {
  const stored = load("settings") as { staysRunning?: unknown } | null;
  return stored?.staysRunning === false;
}

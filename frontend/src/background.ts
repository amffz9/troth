// Troth goes on in the background when its window closes (background.go). The
// first time, that is said before the window closes, with the way to have it
// otherwise; later the window just closes.
import { invoke } from "./bridge";
import { ask } from "./questions";
import { setSetting } from "./settings";
import { state } from "./store";
import { load, save } from "./storage";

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
        setSetting("staysRunning", false);
        answered();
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

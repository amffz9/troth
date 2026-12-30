// One question at a time, above the page, before something is loosened or lost.
// It names what it is about in full, gives the focus to the answer that changes
// nothing, and blocks nothing: the window stays usable while it stands there.
import { changed, state } from "./store";
import { focusPageSoon } from "./opentabs";
import { focusSoon } from "./focus";

export interface Question {
  title: string;
  text: string;
  /** The answer that changes nothing, or, with runSafe, what is recommended. */
  safe: string;
  runSafe?: () => void;
  answer: { label: string; run: () => void };
  /** False once there is no reason to ask any more; the question then goes away. */
  stillOpen: () => boolean;
}

export function ask(question: Question) {
  state.question = question;
  changed();
  focusSoon(() => document.getElementById("safe-answer"));
}

/** Takes the question away without changing anything. */
export function answerSafely() {
  state.question = null;
  changed();
  focusPageSoon();
}

/** The first button. Escape is answerSafely alone, and leaves everything as it is. */
export function answerFirst() {
  const question = state.question;
  answerSafely();
  if (question?.stillOpen()) question.runSafe?.();
}

export function answerQuestion() {
  const question = state.question;
  answerSafely();
  if (question?.stillOpen()) question.answer.run();
}

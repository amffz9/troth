// Messages: what just happened, at the lower right, and sometimes a way to take
// it back. They lie beside the work and never take the focus. One that the user
// may have to act on stays until it is closed; the others leave by themselves.
import { changed, state } from "./store";
import type { Tone } from "./words";

/** In seconds. */
const PASSING = 5;
const WITH_ACTION = 15;

const MOST_AT_ONCE = 4;

export interface Message {
  id: number;
  text: string;
  tone: Tone;
  /** Names the subject: a newer message about the same takes its place. */
  about?: string;
  /** One thing that can be done about it, such as "Undo". */
  action?: { label: string; run: () => void };
  /** Seconds until it leaves, or undefined when it stays. */
  left?: number;
}

export interface MessageOptions {
  tone?: Tone;
  about?: string;
  action?: Message["action"];
  /** Keeps it until somebody closes it. An error always stays. */
  stay?: boolean;
}

let messagesSoFar = 0;

export function say(text: string, options: MessageOptions = {}) {
  const { tone = "quiet", about, action } = options;
  const stays = options.stay || tone === "bad";
  const left = stays ? undefined : action ? WITH_ACTION : PASSING;
  const message: Message = { id: ++messagesSoFar, text, tone, about, action, left };
  // Of those that only pass by, the newest is enough.
  const replaced = (old: Message) => (!!about && old.about === about) || isPassing(old) || old.text === text;
  state.messages = [...state.messages.filter((old) => !replaced(old)), message].slice(-MOST_AT_ONCE);
  changed();
}

/** Says what went wrong, in the program's own words. */
export const sayError = (text: string, about?: string) => say(text, { tone: "bad", about });

const isPassing = (message: Message) => message.left !== undefined && !message.action;

export function closeMessage(id: number) {
  state.messages = state.messages.filter((message) => message.id !== id);
  changed();
}

/** Takes back what was said about something, once it no longer holds. */
export function takeBack(about: string) {
  state.messages = state.messages.filter((message) => message.about !== about);
  changed();
}

/** Takes away the newest message. Returns whether there was one. */
export function closeNewestMessage(): boolean {
  const newest = state.messages.at(-1);
  if (newest) closeMessage(newest.id);
  return !!newest;
}

/** Called once a second while the user is not at the messages. */
export function ageMessages() {
  for (const message of state.messages) if (message.left !== undefined) message.left--;
  const staying = state.messages.filter((message) => message.left === undefined || message.left > 0);
  if (staying.length === state.messages.length) return;
  state.messages = staying;
  changed();
}

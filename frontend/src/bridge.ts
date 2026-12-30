// Calls into the Go program. In the desktop window the web view hands the
// request to the window's process, which passes it on to Troth's own. The
// development browser server speaks the same small protocol.
import type { NumberedEvent, WantedOpen } from "./types";

export interface Reply<T> {
  value?: T;
  error?: string;
  /** True when the program did not answer: whether the call took effect is not known. */
  noAnswer?: boolean;
}

/** A call the core answers from memory takes far less than this. */
const HELD_DEADLINE = 8_000;
/** The program answers an event poll within 20 seconds, with or without events. */
const POLL_DEADLINE = 30_000;

/**
 * Calls one core method. Failures come back in Reply.error, never as a throw.
 * There is no deadline: the call may read a database, and how long that may
 * take is the core's decision.
 */
export function invoke<T>(method: string, args?: Record<string, unknown>): Promise<Reply<T>> {
  return ask<T>(method, args);
}

/** Calls a core method that does no reading, so a late answer means no answer. */
export function invokeHeld<T>(method: string, args?: Record<string, unknown>): Promise<Reply<T>> {
  return ask<T>(method, args, HELD_DEADLINE);
}

let reportNoAnswer = () => {};

/** Sets what happens when a call gets no answer from the program (contact.ts). */
export function onNoAnswer(listener: () => void) {
  reportNoAnswer = listener;
}

async function ask<T>(method: string, args?: Record<string, unknown>, deadline?: number): Promise<Reply<T>> {
  try {
    const reply = (await call("Invoke", [method, args ?? null], deadline)) as Reply<T> | null;
    if (!reply) throw new Error("empty answer");
    return reply;
  } catch {
    reportNoAnswer();
    return {
      error: "The program did not answer, so it is not known whether this took effect.",
      noAnswer: true,
    };
  }
}

export interface EventBatch {
  seq: number;
  reset: boolean;
  events: NumberedEvent[] | null;
  /** What editors asked to show and this window has not taken yet (opens.go). */
  opens?: WantedOpen[];
  /** The program is gone for good, and this window is all that is left of it (window.go). */
  programEnded?: boolean;
}

/**
 * Waits for core events after the given number. Throws when the program does
 * not answer in time or giveUp is aborted.
 */
export async function pollEvents(since: number, giveUp: AbortSignal): Promise<EventBatch> {
  const batch = (await call("Events", [since], POLL_DEADLINE, giveUp)) as EventBatch | null;
  if (!batch) throw new Error("empty answer");
  return batch;
}

const SERVICE = "troth/internal/shell.Service.";
let counter = 0;

async function call(
  method: "Invoke" | "Events" | "SetWindowTheme",
  args: unknown[],
  deadline?: number,
  giveUp?: AbortSignal,
): Promise<unknown> {
  const body = JSON.stringify({
    object: 0,
    method: 0,
    args: { "call-id": `w${Date.now().toString(36)}-${++counter}`, methodName: SERVICE + method, args },
  });
  const controller = new AbortController();
  const stop = () => controller.abort();
  const timer = deadline === undefined ? undefined : window.setTimeout(stop, deadline);
  giveUp?.addEventListener("abort", stop);
  try {
    const response = await fetch("/wails/runtime", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body,
      signal: controller.signal,
    });
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    const text = await response.text();
    return text ? JSON.parse(text) : null;
  } finally {
    window.clearTimeout(timer);
    giveUp?.removeEventListener("abort", stop);
  }
}

// Serialize rapid preference changes so the last choice wins in the native caption.
let caption = Promise.resolve();
export function setWindowTheme(theme: string) {
  if (location.origin !== "http://wails.localhost") return;
  caption = caption
    .then(async () => {
      await call("SetWindowTheme", [theme], HELD_DEADLINE);
    })
    .catch(() => {
      /* A native caption failure must not block the interface. */
    });
}

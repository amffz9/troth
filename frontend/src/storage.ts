// What this window remembers for itself between two starts: its settings and
// the explorer's width. Nothing from a database is ever kept here. The web view
// can refuse storage; then a choice lasts until the window closes.

const PREFIX = "troth.";

export function load(name: string): unknown {
  try {
    return JSON.parse(localStorage.getItem(PREFIX + name) ?? "null");
  } catch {
    return null; // no storage, or text that something else wrote
  }
}

export function save(name: string, value: unknown) {
  try {
    localStorage.setItem(PREFIX + name, JSON.stringify(value));
  } catch {
    // No storage, or a full one.
  }
}

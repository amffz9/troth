// Queries that AI assistants suggest (internal/mcp/suggest.go). They wait in
// the program until the user opens or dismisses them. Opening one makes an
// ordinary query tab that says where its text came from; nothing here runs it.
import { invoke } from "./bridge";
import { change, refetchMCP } from "./mcpActions";
import type { MenuItem } from "./menu";
import { noContact } from "./menuitems";
import { sayError } from "./messages";
import { focusPageSoon, openTab } from "./opentabs";
import { makeQueryTab } from "./queryActions";
import { saveQueriesSoon } from "./savedQueries";
import { state } from "./store";
import type { MCPSuggestedSQL, MCPSuggestion } from "./types";

/** Those that wait, the oldest first. */
export const suggestedQueries = (): MCPSuggestion[] => state.mcp.view?.suggestions ?? [];

export const assistantName = (given: string) => given || "An AI assistant";

export async function openSuggested({ id }: MCPSuggestion) {
  const reply = await invoke<MCPSuggestedSQL>("takeMCPSuggestion", { suggestion: id });
  void refetchMCP();
  if (!reply.value || reply.error) return sayError(reply.error ?? "The suggestion is empty.", "suggestions");
  const { profile, database, assistant, title, why, sql } = reply.value;
  // The title is kept with the text, so it still says "Suggested" after Troth was started again.
  const tab = makeQueryTab({ profile, db: database }, title ? `Suggested: ${title}` : "Suggested query", sql);
  openTab({ ...tab, suggestedBy: { assistant, why } });
  saveQueriesSoon(); // the program has let go of the text
}

/** Dismisses those the user saw, and none that came meanwhile. */
export async function dismissSuggested(seen: MCPSuggestion[]) {
  const suggestions = seen.map(({ id }) => id);
  await change("Dismissing a suggestion", "dismissMCPSuggestions", { suggestions });
  focusPageSoon(); // the button that had the focus is gone
}

/** The entry of Troth's menu, and so of the list of actions, that has them all. */
export function suggestedQueriesItem(): MenuItem {
  const waiting = suggestedQueries();
  return {
    label: "Suggested queries",
    icon: "query" as const,
    note: waiting.length ? String(waiting.length) : undefined,
    off: waiting.length ? noContact() : "No AI assistant has suggested one",
    items: [
      ...waiting.map((one) => ({
        label: `Open ${one.title || "a query without a title"}`,
        note: assistantName(one.assistant),
        run: () => void openSuggested(one),
      })),
      { label: "Dismiss all", run: () => void dismissSuggested(waiting) },
    ],
  };
}

// AI assistants (MCP): the switch, the approved databases and the open
// sessions. What assistants suggest is in suggestedQueries.ts. The program decides everything (internal/mcp); the window asks it
// and shows the answer. Every approval is one of these calls, made by the
// user here; nothing an assistant sends can approve anything.
import { invoke, invokeHeld } from "./bridge";
import type { MenuItem } from "./menu";
import { noContact } from "./menuitems";
import { say, sayError } from "./messages";
import { placeName } from "./places";
import { changed, state } from "./store";
import type { DatabaseView, MCPDatabase, MCPState } from "./types";
import { waitFor } from "./waits";
import { showSettings } from "./windowactions";

/** Counts fetches, so that an older answer never replaces a newer one. */
let fetches = 0;

/** Asks the program what assistants may read now. */
export async function refetchMCP() {
  const round = ++fetches;
  const reply = await invokeHeld<MCPState>("mcpState");
  if (round !== fetches || reply.noAnswer) return; // the banner says that the program did not answer
  state.mcp = reply.error ? { error: reply.error } : { view: reply.value };
  changed();
}

/** Takes the state a change answered with, and says why it was refused, if it was. */
export async function change(what: string, method: string, args: Record<string, unknown>): Promise<boolean> {
  const reply = await waitFor(what, undefined, invoke<MCPState>(method, args));
  if (reply.value) {
    ++fetches;
    state.mcp = { view: reply.value };
    changed();
  } else void refetchMCP();
  if (reply.error) sayError(reply.error, "mcp");
  return !reply.error;
}

export const setMCPEnabled = (enabled: boolean) =>
  change(enabled ? "Turning MCP on" : "Turning MCP off", "setMCPEnabled", { enabled });

export async function approveMCP(profile: string, database: string) {
  const name = placeName({ profile, db: database });
  if (!(await change(`Sharing ${name} with assistants`, "approveMCPDatabase", { profile, database }))) return;
  const off = !state.mcp.view?.enabled;
  say(`${name} is shared with AI assistants${off ? " once MCP is turned on in Settings" : ""}.`, {
    about: "mcp",
    action: off ? { label: "Settings", run: openAssistantSettings } : undefined,
  });
}

export async function revokeMCP(profile: string, database: string) {
  const name = placeName({ profile, db: database });
  if (await change(`Ending sharing of ${name}`, "revokeMCPDatabase", { profile, database }))
    say(`${name} is no longer shared with AI assistants.`, { about: "mcp" });
}

export async function endMCPSession(id: string) {
  const reply = await waitFor(
    "Ending an assistant session",
    undefined,
    invoke<null>("endMCPSession", { session: id }),
  );
  if (reply.error) sayError(reply.error, "mcp");
  void refetchMCP();
}

/** The approval of a database, if it has one. */
export const approvalOf = (profile: string, database: string): MCPDatabase | undefined =>
  state.mcp.view?.databases.find((one) => one.profile === profile && one.database === database);

/** The entry of a database's menu that shares it with assistants, or stops that. */
export function assistantsItem(profile: string, database: DatabaseView): MenuItem {
  const { view, error } = state.mcp;
  const off =
    noContact() ?? (view ? undefined : (error ?? "Troth has not said yet what assistants may read"));
  const approval = approvalOf(profile, database.id);
  if (approval?.identityChanged)
    return {
      label: "Share with AI assistants again",
      note: "Another database answers",
      off,
      run: () => void approveMCP(profile, database.id),
    };
  if (approval)
    return {
      label: "Stop sharing with AI assistants",
      note: view?.enabled ? undefined : "MCP is off",
      off,
      run: () => void revokeMCP(profile, database.id),
    };
  return {
    label: "Share with AI assistants",
    note: view?.enabled ? undefined : "MCP is off",
    off,
    run: () => void approveMCP(profile, database.id),
  };
}

/** Opens the settings at the section about assistants. */
export function openAssistantSettings() {
  showSettings(() => document.getElementById("mcp-enabled"));
}

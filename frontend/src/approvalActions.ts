// Approval actions (design §3.3). Approving sends back the evidence token of
// each row as it was selected, so the core refuses what moved on since.
import { invoke } from "./bridge";
import type { ApprovalView, Environment } from "./types";
import { activate, type ApprovalTab, changed, isOpen, notify, state } from "./store";
import { refetchApproval, refetchConnections, refetchWarnings } from "./heldViews";
import { itemsToApprove, reselectUnchanged } from "./approvalSelection";

export async function openApproval(profileId: string) {
  const id = "approval:" + profileId;
  let tab = state.tabs.find((x) => x.id === id) as ApprovalTab | undefined;
  if (!tab) {
    tab = {
      id,
      kind: "approval",
      profile: profileId,
      busy: false,
      selected: new Map(),
      changedEvidence: new Set(),
      envs: {},
      bulkEnv: "",
      evidence: new Set(),
    };
    state.tabs.push(tab);
  }
  activate(id);
  await refetchApproval(tab);
}

export async function approveSelected(tab: ApprovalTab) {
  const items = itemsToApprove(tab);
  if (!items.length) {
    tab.error = "Nothing is selected.";
    changed();
    return;
  }
  // The selection is taken out while the core works: approving changes the
  // evidence of these rows, which must not count as a change behind the user.
  const sent = [...tab.selected.values()];
  tab.selected.clear();
  tab.busy = true;
  tab.error = undefined;
  changed();
  const reply = await invoke<ApprovalView>("approve", { profile: tab.profile, items });
  tab.busy = false;
  tab.error = reply.error;
  changed();
  await Promise.all([
    refetchConnections(),
    refetchWarnings(),
    isOpen(tab) ? refetchApproval(tab) : undefined,
  ]);
  if (reply.error) reselectUnchanged(tab, sent);
  else for (const item of items) delete tab.envs[item.id];
  changed();
}

export async function setEnvironment(profileId: string, db: string, env: Environment) {
  const reply = await invoke("setEnvironment", { profile: profileId, database: db, environment: env });
  if (reply.error) notify(reply.error);
  const panel = state.tabs.find((tab) => tab.kind === "approval" && tab.profile === profileId) as
    ApprovalTab | undefined;
  await Promise.all([refetchConnections(), refetchWarnings(), panel && refetchApproval(panel)]);
}

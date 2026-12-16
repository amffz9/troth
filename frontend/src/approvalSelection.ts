// Which approval rows are selected, bound to the evidence the user saw. A row
// is kept exactly as it was shown when it was selected, with the token the core
// gave that evidence. Approving sends that token and never a later one, so the
// user can only approve what was on screen when they chose it.
import type { ApprovalTab } from "./store";
import type { ApprovalRow, ApproveItem, Environment } from "./types";

export function selectRow(tab: ApprovalTab, row: ApprovalRow) {
  tab.selected.set(row.id, row);
  tab.changedEvidence.delete(row.id); // the user has now looked at it again
}

export function deselectRow(tab: ApprovalTab, rowId: string) {
  tab.selected.delete(rowId);
}

/**
 * After the rows were fetched again: clears every selection whose evidence is
 * not the one the user selected, and remembers the row so the panel can say so.
 * The environment chosen for it goes too; it was chosen for the old evidence.
 */
export function dropChangedSelections(tab: ApprovalTab) {
  for (const [rowId, selected] of [...tab.selected]) {
    if (isStillSelectable(tab, selected)) continue;
    tab.selected.delete(rowId);
    tab.changedEvidence.add(rowId);
    delete tab.envs[rowId];
  }
}

function isStillSelectable(tab: ApprovalTab, selected: ApprovalRow): boolean {
  const now = tab.view?.rows?.find((row) => row.id === selected.id);
  return !!now && now.canApprove && now.evidenceToken === selected.evidenceToken;
}

/** The environment shown for a row: the user's choice, or else the core's. */
export function shownEnvironment(tab: ApprovalTab, row: ApprovalRow): Environment {
  return tab.envs[row.id] ?? row.environment;
}

/** What approving sends: the stored tokens, with the environments as shown. */
export function itemsToApprove(tab: ApprovalTab): ApproveItem[] {
  return (tab.view?.rows ?? [])
    .filter((row) => tab.selected.has(row.id))
    .map((row) => ({
      id: row.id,
      evidenceToken: tab.selected.get(row.id)!.evidenceToken,
      environment: shownEnvironment(tab, row),
    }));
}

/** Selects rows again after approving failed, where their evidence is still the same. */
export function reselectUnchanged(tab: ApprovalTab, rows: Iterable<ApprovalRow>) {
  for (const row of rows) if (isStillSelectable(tab, row)) tab.selected.set(row.id, row);
}

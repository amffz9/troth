// Changing the structure of a database: a tab with a form, the plan the
// program writes from it, and the run. Nothing runs before the user has seen
// the plan's SQL, its warnings and the database it runs on, and confirmed.
// The program decides everything: what can be changed, which values are
// right, the SQL, and whether it may run.
import { invoke } from "./bridge";
import { changeOf, type ChangeDraft, needsNoInput, newDraft } from "./changedraft";
import { focusSoon } from "./focus";
import { say } from "./messages";
import { activate, openTab } from "./opentabs";
import { placeName } from "./places";
import { newQuery } from "./queryActions";
import { type ChangeTab, changed, isOpen, state } from "./store";
import { qualifiedName } from "./text";
import type { ChangeKind, ChangeOptions, ObjectKey, PlanOutcome, PlanView } from "./types";
import { copyText } from "./ui";
import { waitFor } from "./waits";

export interface ChangeTarget {
  profile: string;
  db: string;
  /** The table, for every change but a new table. */
  table?: { key: ObjectKey; schema: string; name: string };
}

let opened = 0;

/** Opens a form for a change. A drop needs nothing typed, so its plan is written at once. */
export function openChange(target: ChangeTarget, kind: ChangeKind, values: Partial<ChangeDraft> = {}) {
  const { table } = target;
  const tab: ChangeTab = {
    id: `change:${++opened}`,
    kind: "change",
    profile: target.profile,
    db: target.db,
    table: table?.key,
    tableName: table && qualifiedName(table.schema, table.name),
    title: "Change",
    draft: newDraft(kind, values),
    busy: true,
  };
  openTab(tab);
  void loadOptions(tab);
}

/** A change tab that was closed comes back with its form as it was, and no plan. */
export function reopenChange(closed: ChangeTab, at?: number) {
  const tab: ChangeTab = { ...closed, plan: undefined, outcome: undefined, error: undefined, busy: true };
  openTab(tab, at);
  void loadOptions(tab);
}

const placeOf = (tab: ChangeTab) => ({ profile: tab.profile, db: tab.db });

export async function loadOptions(tab: ChangeTab) {
  tab.busy = true;
  tab.error = undefined;
  changed();
  const reply = await waitFor(
    `Finding out what can be changed in ${placeName(placeOf(tab))}`,
    placeOf(tab),
    invoke<ChangeOptions>("changeOptions", { profile: tab.profile, database: tab.db }),
  );
  if (!isOpen(tab)) return;
  tab.busy = false;
  tab.error = reply.error;
  if (reply.value) {
    tab.options = reply.value;
    tab.title = titleOf(tab);
    // A schema stands in the form from the start: the one the program says names go to.
    if (reply.value.features.schemas) {
      tab.draft.schema ||= reply.value.defaultSchema;
      tab.draft.refSchema ||= reply.value.defaultSchema;
    }
  }
  changed();
  if (reply.value && needsNoInput(tab.draft.kind)) void review(tab);
  else focusSoon(() => document.querySelector<HTMLElement>(".change-form input, .change-form select"));
}

/** The operation in the program's words, with the table it is about. */
function titleOf(tab: ChangeTab): string {
  const words = changeOperation(tab);
  return tab.tableName ? `${words}: ${tab.tableName}` : words;
}

export const changeOperation = (tab: ChangeTab): string =>
  tab.options?.operations?.find((one) => one.kind === tab.draft.kind)?.title ?? "Apply change";

/** Asks the program to write the plan. It reads the table again first. */
export async function review(tab: ChangeTab) {
  if (tab.busy) return;
  forgetPlan(tab);
  tab.busy = true;
  tab.error = undefined;
  changed();
  const reply = await waitFor(
    `Writing the change for ${placeName(placeOf(tab))}`,
    placeOf(tab),
    invoke<PlanView>("planChange", {
      profile: tab.profile,
      database: tab.db,
      change: changeOf(tab.draft, tab.table),
    }),
  );
  if (!isOpen(tab)) {
    if (reply.value?.id) void invoke("discardPlan", { plan: reply.value.id });
    return;
  }
  tab.busy = false;
  tab.error = reply.error;
  tab.plan = reply.value;
  changed();
  if (isReviewed(tab)) focusSoon(() => document.querySelector<HTMLElement>(".change-review"));
}

/** Whether the plan is shown, rather than the form. */
export const isReviewed = (tab: ChangeTab) =>
  !!tab.plan && tab.plan.problems.length === 0 && !!tab.plan.script;

/** Puts a plan aside that will not run, so the program forgets it. */
function forgetPlan(tab: ChangeTab) {
  const id = tab.plan?.id;
  tab.plan = undefined;
  tab.outcome = undefined;
  if (id) void invoke("discardPlan", { plan: id });
}

/** Back to the form, to change what was typed. */
export function editAgain(tab: ChangeTab) {
  forgetPlan(tab);
  changed();
  focusSoon(() => document.querySelector<HTMLElement>(".change-form input, .change-form select"));
}

/** Runs the plan once. Its outcome is the program's; nothing is tried again by itself. */
export async function runPlan(tab: ChangeTab) {
  const plan = tab.plan;
  if (!plan?.id || !plan.canRun || tab.busy) return;
  tab.busy = true;
  tab.plan = { ...plan, id: undefined, canRun: false, noRun: "This plan has been sent. A plan runs once." };
  state.runningChanges.add(tab);
  changed();
  const reply = await waitFor(
    `Changing ${plan.database}`,
    placeOf(tab),
    invoke<PlanOutcome>("runPlan", { plan: plan.id }),
  );
  state.runningChanges.delete(tab);
  tab.busy = false;
  tab.error = reply.noAnswer ? undefined : reply.error;
  tab.outcome = reply.value ?? {
    database: plan.database,
    state: reply.noAnswer || !reply.error ? "unknown" : "refused",
    summary:
      reply.noAnswer || !reply.error
        ? "Reconnect and refresh the schema before planning another change. The server may have applied this plan."
        : reply.error,
    steps: [],
    replan: true,
  };
  changed();
  if (reply.value) {
    const tone = reply.value.state === "committed" ? "ok" : reply.value.state === "unknown" ? "bad" : "warn";
    say(reply.value.summary, { tone });
  }
  if (isOpen(tab)) activate(tab.id);
}

export async function copyScript(text: string) {
  if (await copyText(text)) say("Copied the script.");
  else say("The script could not be copied.", { tone: "warn" });
}

/** Opens the script in a query tab of the same database, where it runs only as a query does. */
export function openInQuery(tab: ChangeTab, text: string) {
  newQuery(placeOf(tab), text);
}

/** The tables held for the database, for completing names. */
export const heldTables = (tab: ChangeTab) => tab.options?.tables ?? [];

/** The columns of the table the change is about, as held with the names. */
export function columnsOfTable(tab: ChangeTab): string[] | undefined {
  if (!tab.tableName) return undefined;
  return heldTables(tab).find((table) => qualifiedName(table.schema, table.name) === tab.tableName)?.columns;
}

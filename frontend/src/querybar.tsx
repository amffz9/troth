// The bar between the text of a query and its results: Run or Stop, whether and
// how it may run here, what happens to changes, and the open transaction.
import { useState } from "preact/hooks";
import { AllowQuestion } from "./allowquestion";
import { Icon } from "./icons";
import { openMenuUnder } from "./menu";
import { environmentItem } from "./menuitems";
import { databaseStep } from "./nextstep";
import { allowOnLive, endTransaction, runQuery, setTransactionMode, stopQuery } from "./queryActions";
import { focusEditor, selectionOf } from "./sqleditor";
import { conn, dbView, type QueryTab, state } from "./store";
import type { QueryRight, TransactionMode, TransactionView } from "./types";
import { Btn, T } from "./ui";
import { Elapsed, Later } from "./waitview";
import { counted, shownKeys } from "./words";

/** The ways to treat changes, as they are offered. */
export const modes: Record<TransactionMode, { label: string; why: string }> = {
  ask: {
    label: "Ask before keeping changes",
    why: "A statement that changes data opens a transaction. Nothing is kept until you press Commit.",
  },
  each: {
    label: "Keep each change at once",
    why: "Every statement is kept as soon as it has run. It cannot be rolled back.",
  },
  manual: {
    label: "Manual",
    why: "The first statement opens a transaction, also one that only reads. It ends with Commit or Rollback.",
  },
};

export function QueryBar(props: { tab: QueryTab }) {
  const { tab } = props;
  const [isAsking, setAsking] = useState(false);
  const { right, transaction } = tab.held ?? {};
  const isBlocked = !!right && !right.allow;
  const asks = isAsking && isBlocked && right.mayAllow;
  return (
    <>
      <div class="query-bar" role="toolbar" aria-label="Run and transaction">
        <RunButton tab={tab} />
        {right && !asks && <Right tab={tab} right={right} onAsk={() => setAsking(true)} />}
        {/* On live only statements that read are sent, so there is nothing to keep. */}
        {right?.allow && transaction && (!right.live || transaction.open) && (
          <ModeButton tab={tab} transaction={transaction} />
        )}
        {transaction?.open && <Transaction tab={tab} transaction={transaction} />}
      </div>
      {asks && (
        <AllowQuestion
          tab={tab}
          onRefuse={() => {
            setAsking(false);
            focusEditor();
          }}
          onAllow={() => {
            setAsking(false);
            focusEditor();
            void allowOnLive(tab);
          }}
        />
      )}
    </>
  );
}

function RunButton(props: { tab: QueryTab }) {
  const { tab } = props;
  const { run, right, transaction } = tab.held ?? {};
  if (run?.state === "running")
    return (
      <button
        type="button"
        id="query-run"
        class="btn"
        disabled={run.stopping}
        onClick={() => void stopQuery(tab)}
      >
        <Icon name="stop" /> {run.stopping ? "Stopping…" : "Stop"}
      </button>
    );
  const { from, to } = selectionOf(tab);
  const isLive = !!right?.live;
  const environment = dbView(tab.profile, tab.db)?.environment;
  const verb = !isLive ? "Run" : environment === "" ? "Run, as on live" : "Run on live";
  const isOff = state.contactLost !== undefined || (!!right && !right.allow) || !!transaction?.ending;
  return (
    <button
      type="button"
      id="query-run"
      class={"btn " + (isLive ? "on-live-button" : "primary")}
      title={`${shownKeys("Ctrl+Enter")}. Runs what is selected, or else everything`}
      disabled={isOff}
      onClick={() => void runQuery(tab)}
    >
      <Icon name="play" /> {verb + (from < to ? ": selection" : "")}
    </button>
  );
}

/** What stands in the way of running it here, or what is special about it. */
function Right(props: { tab: QueryTab; right: QueryRight; onAsk: () => void }) {
  const { tab, right } = props;
  if (right.allow)
    return right.words ? (
      <span class={"query-right" + (right.warn ? " t-warn" : "")}>
        <Icon name={right.warn ? "warn" : "lock"} /> <T text={right.words} />
      </span>
    ) : null;
  const connection = conn(tab.profile);
  const database = dbView(tab.profile, tab.db);
  const step = !right.mayAllow && connection && database ? databaseStep(connection, database) : undefined;
  return (
    <>
      <span class="query-right t-warn" role="status">
        <Icon name="warn" /> <T text={right.reason} />
      </span>
      {right.mayAllow && database?.environment === "" && (
        <button
          type="button"
          class="btn"
          aria-haspopup="menu"
          onClick={(event) =>
            openMenuUnder(event.currentTarget, {
              groups: [environmentItem({ profile: tab.profile, db: tab.db }).items ?? []],
            })
          }
        >
          Set the environment…
        </button>
      )}
      {right.mayAllow && <Btn onClick={props.onAsk}>Allow for this session…</Btn>}
      {step && <Btn onClick={step.run}>{step.label}</Btn>}
    </>
  );
}

function ModeButton(props: { tab: QueryTab; transaction: TransactionView }) {
  const { tab, transaction } = props;
  const { mode, open } = transaction;
  const choose = (button: Element) =>
    openMenuUnder(button, {
      head: { title: "When a statement changes data" },
      groups: [
        (Object.keys(modes) as TransactionMode[]).map((value) => ({
          label: modes[value].label,
          note: "",
          choice: "radio" as const,
          on: value === mode,
          run: () => void setTransactionMode(tab, value),
        })),
      ],
    });
  return (
    <button
      type="button"
      id="query-mode"
      class={"btn" + (mode === "each" ? " t-warn" : "")}
      aria-haspopup="menu"
      disabled={open}
      title={open ? "Commit or roll back first" : modes[mode].why}
      onClick={(event) => choose(event.currentTarget)}
    >
      {modes[mode].label} <Icon name="down" />
    </button>
  );
}

function Transaction(props: { tab: QueryTab; transaction: TransactionView }) {
  const { tab, transaction } = props;
  const { since, rows, ending, onlyRollback } = transaction;
  const isRunning = tab.held?.run?.state === "running";
  const isOff = isRunning || state.contactLost !== undefined;
  return (
    <span class="query-transaction">
      <Icon name="warn" />
      <span>
        Open for <b>{since && <Elapsed since={Date.parse(since)} />}</b>
        {rows ? `, ${counted(rows, "row")} changed` : ", nothing changed yet"}
        {onlyRollback && ". After the error it can only be rolled back"}
      </span>
      {ending ? (
        <Ending tab={tab} ending={ending} />
      ) : (
        <>
          <Btn
            id="query-commit"
            title={shownKeys("Ctrl+Shift+Enter")}
            disabled={isOff || onlyRollback}
            onClick={() => void endTransaction(tab, true)}
          >
            Commit
          </Btn>
          <Btn
            id="query-rollback"
            title={shownKeys("Ctrl+Shift+Backspace")}
            disabled={isOff}
            onClick={() => void endTransaction(tab, false)}
          >
            Rollback
          </Btn>
        </>
      )}
    </span>
  );
}

/** The server was asked to end it. */
function Ending(props: { tab: QueryTab; ending: "commit" | "rollback" }) {
  return (
    <Later>
      <span role="status">{props.ending === "commit" ? "Committing…" : "Rolling back…"}</span>
      <Btn onClick={() => void stopQuery(props.tab)}>Stop waiting</Btn>
    </Later>
  );
}

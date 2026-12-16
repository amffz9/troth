// The approval panel (design §3.3): databases grouped by what changed, with
// the evidence, an environment for each, and select all per group. Nothing is
// preselected; the words and reasons come from the core.
import { changed, conn, type ApprovalTab } from "./store";
import { deselectRow, selectRow, shownEnvironment } from "./approvalSelection";
import { dateTime, vis } from "./text";
import type { ApprovalGroup as ApprovalGroupName, ApprovalRow, DatabaseEvidence, Environment } from "./types";
import { Banner, Btn, Chip, Env, Id, OutdatedBanner, StateWord, T } from "./ui";
import { connectionWord, groupOrder, groupWord } from "./words";
import { connectionsUnconfirmed } from "./heldViews";
import { approveSelected, setEnvironment } from "./approvalActions";
import { refreshServer } from "./connectionActions";

export function ApprovalPanel(props: { tab: ApprovalTab }) {
  const tab = props.tab;
  const rows = tab.view?.rows ?? [];
  return (
    <div class="approval">
      <ApprovalHeader tab={tab} />
      <p class="hint quiet small">
        Nothing is preselected. Until a database is approved, only its evidence is shown.
      </p>
      <Banner error={tab.error} />
      <OutdatedBanner view={tab.id} />
      <ChangedEvidenceNotice tab={tab} />
      {!tab.view && <div class="quiet pad">Reading…</div>}
      <table class="grid approve">
        <colgroup>
          <col class="w-cb" />
          <col class="w-name" />
          <col />
          <col class="w-env" />
          <col class="w-acts" />
        </colgroup>
        <tbody>
          {groupOrder.map((group) => (
            <ApprovalGroup key={group} tab={tab} group={group} rows={rows.filter((r) => r.group === group)} />
          ))}
        </tbody>
      </table>
      <ApprovalFooter tab={tab} />
    </div>
  );
}

/** Says that the window cleared a selection, because approving needs the evidence the user saw. */
function ChangedEvidenceNotice(props: { tab: ApprovalTab }) {
  const { tab } = props;
  const count = tab.changedEvidence.size;
  if (!count) return null;
  return (
    <div class="banner t-warn changed-evidence" role="alert">
      <strong>⚠ EVIDENCE CHANGED</strong>
      <span class="reason">
        {count === 1 ? "A database you selected" : `${count} databases you selected`} changed since you
        selected it, so it is no longer selected. Look at the evidence again before you select it.
      </span>
      <Btn
        cls="small"
        about="changed evidence"
        onClick={() => {
          tab.changedEvidence.clear();
          changed();
        }}
      >
        Dismiss
      </Btn>
    </div>
  );
}

/** Which server and login the list comes from, and a way to read it again. */
function ApprovalHeader(props: { tab: ApprovalTab }) {
  const tab = props.tab;
  const connection = conn(tab.profile);
  return (
    <div class="ohead">
      <span class="title">Databases on</span>
      {connection && <Chip profile={connection.profile} />}
      {connection && <span class="id">{vis(`${connection.profile.host}:${connection.profile.port}`)}</span>}
      <span class="quiet">login</span> <T text={tab.view?.principal ?? connection?.profile.user} cls="id" />
      {connection && <StateWord word={connectionWord(connection, connectionsUnconfirmed())} />}
      <span class="grow" />
      <Btn cls="small" about={connection?.profile.label} onClick={() => void refreshServer(tab.profile)}>
        Read the server list again
      </Btn>
    </div>
  );
}

/** One group (changed, renamed, new…) with its select-all button and rows. */
function ApprovalGroup(props: { tab: ApprovalTab; group: ApprovalGroupName; rows: ApprovalRow[] }) {
  const { tab, group, rows } = props;
  if (!rows.length) return null;
  const selectable = rows.filter((r) => r.canApprove);
  const allSelected = selectable.length > 0 && selectable.every((r) => tab.selected.has(r.id));
  const toggleAll = () => {
    for (const row of selectable) {
      if (allSelected) deselectRow(tab, row.id);
      else selectRow(tab, row);
    }
    changed();
  };
  return (
    <>
      <tr class={`ghead g-${group}`}>
        <th colSpan={5}>
          <span class="small-heading gname">
            {groupWord[group]} ({rows.length})
          </span>
          {selectable.length > 0 && (
            <Btn cls="small" id={`selall-${group}`} onClick={toggleAll}>
              {allSelected ? "Clear selection" : `Select all ${groupWord[group].toLowerCase()}`}
            </Btn>
          )}
        </th>
      </tr>
      {rows.map((row) => (
        <ApprovalRowView key={row.id} tab={tab} row={row} />
      ))}
    </>
  );
}

function ApprovalRowView(props: { tab: ApprovalTab; row: ApprovalRow }) {
  const { tab, row } = props;
  const name = vis(rowName(row));
  const setSelected = (on: boolean) => {
    if (on) selectRow(tab, row);
    else deselectRow(tab, row.id);
    changed();
  };
  const toggleEvidence = () => {
    if (tab.evidence.has(row.id)) tab.evidence.delete(row.id);
    else tab.evidence.add(row.id);
    changed();
  };
  return (
    <tr class={`arow g-${row.group}`}>
      <td class="cb">
        {row.canApprove && (
          <input
            type="checkbox"
            aria-label={`Select ${name}`}
            checked={tab.selected.has(row.id)}
            onChange={(e) => setSelected((e.currentTarget as HTMLInputElement).checked)}
          />
        )}
      </td>
      <td>
        <Id text={rowName(row)} />
      </td>
      <td class="diffs">
        {tab.changedEvidence.has(row.id) && (
          <div class="small t-warn">⚠ The evidence changed since you selected this. Look at it again.</div>
        )}
        {(row.differences ?? []).map((difference, i) => (
          <div key={i} class="diff">
            <T text={difference} />
          </div>
        ))}
        {row.reason && (
          <div class={"small " + (row.canApprove ? "quiet" : "t-warn")}>
            <T text={row.reason} />
          </div>
        )}
        {tab.evidence.has(row.id) && (
          <div class="evidence quiet small">
            <div>
              approved: <T text={evidence(row.approved)} cls="id" />
            </div>
            <div>
              observed: <T text={evidence(row.observed)} cls="id" />
            </div>
          </div>
        )}
        <div class="quiet small">
          <T text={row.strength} />
        </div>
      </td>
      <td>
        <RowEnvironment tab={tab} row={row} label={`Environment for ${name}`} />
        {row.approvedAt && <div class="quiet small">approved {dateTime(row.approvedAt)}</div>}
      </td>
      <td class="acts">
        {row.group === "cannot-verify" && (
          <Btn cls="small" about={rowName(row)} onClick={() => void refreshServer(tab.profile)}>
            Retry
          </Btn>
        )}
        <Btn cls="small" about={rowName(row)} onClick={toggleEvidence}>
          {tab.evidence.has(row.id) ? "Hide evidence" : "Show evidence"}
        </Btn>
      </td>
    </tr>
  );
}

/**
 * A row being approved takes its environment with the approval. An unchanged
 * row's environment is set at once. Other rows only show theirs.
 */
function RowEnvironment(props: { tab: ApprovalTab; row: ApprovalRow; label: string }) {
  const { tab, row, label } = props;
  if (row.canApprove) {
    return (
      <EnvSelect
        label={label}
        value={shownEnvironment(tab, row)}
        onChange={(env) => {
          tab.envs[row.id] = env;
          changed();
        }}
      />
    );
  }
  if (row.group === "unchanged") {
    return (
      <EnvSelect
        label={label}
        value={row.environment}
        onChange={(env) => void setEnvironment(tab.profile, row.id, env)}
      />
    );
  }
  return <Env env={row.environment} />;
}

function ApprovalFooter(props: { tab: ApprovalTab }) {
  const { tab } = props;
  const applyToSelected = () => {
    for (const id of tab.selected.keys()) tab.envs[id] = tab.bulkEnv;
    changed();
  };
  return (
    <div class="afoot">
      <Btn id="approve-selected" cls="primary" disabled={tab.busy} onClick={() => void approveSelected(tab)}>
        Approve {tab.selected.size} selected
      </Btn>
      <label class="inline">
        Set environment for selected
        <EnvSelect
          id="bulk-env"
          label="Environment for selected"
          value={tab.bulkEnv}
          onChange={(env) => {
            tab.bulkEnv = env;
            changed();
          }}
        />
      </label>
      <Btn id="bulk-apply" cls="small" onClick={applyToSelected}>
        Apply to selected
      </Btn>
    </div>
  );
}

const envOptions: Array<{ v: Environment; label: string }> = [
  { v: "", label: "unset (treated as live)" },
  { v: "dev", label: "dev" },
  { v: "staging", label: "staging" },
  { v: "live", label: "live" },
];

function EnvSelect(props: {
  value: Environment;
  onChange: (e: Environment) => void;
  label: string;
  id?: string;
}) {
  return (
    <select
      id={props.id}
      aria-label={props.label}
      value={props.value}
      onChange={(e) => props.onChange((e.currentTarget as HTMLSelectElement).value as Environment)}
    >
      {envOptions.map((o) => (
        <option key={o.v} value={o.v}>
          {o.label}
        </option>
      ))}
    </select>
  );
}

function evidence(e: DatabaseEvidence | null) {
  if (!e) return "not returned";
  return `${e.name} · server ${e.serverName || "not returned"} · GUID ${e.guid || "not returned"} · created ${e.createDate} · ${e.state}`;
}

function rowName(r: ApprovalRow) {
  return r.observed?.name ?? r.approved?.name ?? "";
}

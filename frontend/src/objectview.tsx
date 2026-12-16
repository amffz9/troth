// An open object: its place, state and the Structure and Source views. The
// header always names connection, database and environment (design §7).
import { conn, dbView, isUnconfirmed, type ObjectTab, refusingOne } from "./store";
import { hhmmss } from "./text";
import type { DatabaseView } from "./types";
import { Banner, Btn, Chip, Env, Id, OutdatedBanner, Qual, StateWord, T, UnitWord } from "./ui";
import { classWord, identityWord } from "./words";
import { openDetailsOfTab } from "./lookupActions";
import { readObject, showSource, showStructure } from "./objectActions";
import { Structure } from "./structure";
import { Source } from "./sourceview";

/** How far what the tab holds may be shown, from everything the window knows. */
export interface Standing {
  database?: DatabaseView;
  /** Read before the identity changed: shown, but never as current. */
  history: boolean;
  /** Why the database's data may not be shown now; undefined when it may. */
  refusal?: string;
  /** The window cannot say that what it holds is current. */
  unconfirmed: boolean;
}

function standingOf(tab: ObjectTab): Standing {
  const listed = dbView(tab.profile, tab.key.db);
  const database = listed ? refusingOne(listed, tab.view?.database) : tab.view?.database;
  const history = tab.view?.history ?? false;
  const refused = !!database && !database.show.allow && !history;
  return {
    database,
    history,
    refusal: refused ? database.show.reason || "This database's data may not be shown now." : undefined,
    unconfirmed: refused || history || isUnconfirmed(tab.id),
  };
}

export function ObjectPanel(props: { tab: ObjectTab }) {
  const tab = props.tab;
  const unit = tab.view?.unit;
  const standing = standingOf(tab);
  return (
    <div class="objpanel">
      <ObjectHeader tab={tab} standing={standing} />
      {standing.history && (
        <div class="banner t-bad" role="status">
          <strong>HISTORY</strong>
          <span class="reason">Earlier data, read before the identity changed. Not current.</span>
        </div>
      )}
      {standing.refusal && (
        <div class="banner t-bad refusal" role="status">
          <strong>⚠ NOT SHOWN</strong>
          <span class="reason">
            <T text={standing.refusal} />
          </span>
        </div>
      )}
      <OutdatedBanner view={tab.id} />
      <Banner
        mark={unit?.mark}
        unconfirmed={standing.unconfirmed}
        error={tab.error ?? unit?.error}
        attempt={unit?.attempt}
      />
      <div class="subtabs" role="tablist" aria-label="Object view">
        <SubTab label="Structure" on={tab.sub === "structure"} onClick={() => showStructure(tab)} />
        <SubTab label="Source / DDL" on={tab.sub === "source"} onClick={() => void showSource(tab)} />
      </div>
      <div
        role="tabpanel"
        id="object-view"
        aria-label={tab.sub === "structure" ? "Structure" : "Source / DDL"}
      >
        {!standing.refusal && <ObjectContent tab={tab} standing={standing} />}
      </div>
    </div>
  );
}

function ObjectContent(props: { tab: ObjectTab; standing: Standing }) {
  const { tab, standing } = props;
  if (tab.sub === "source") return <Source tab={tab} standing={standing} />;
  if (!tab.view) return <div class="quiet pad">Reading…</div>;
  return <Structure view={tab.view} />;
}

/**
 * The place and state wrap on the left; the buttons keep the top right, so a
 * narrow tab does not spend a whole row on them.
 */
function ObjectHeader(props: { tab: ObjectTab; standing: Standing }) {
  const { tab, standing } = props;
  const { database } = standing;
  const connection = conn(tab.profile);
  const unit = tab.view?.unit;
  const object = tab.view?.detail?.object;
  return (
    <div class="ohead ohead-split">
      <div class="ohead-main">
        {connection && <Chip profile={connection.profile} />}
        <span class="sep">›</span>
        {database && <Id text={database.name} />}
        <span class="sep">›</span>
        {object ? <Qual schema={object.schema} name={object.name} /> : <T text={tab.title} cls="id" />}
        {tab.openedAs !== tab.title && (
          <span class="quiet">
            was <Id text={tab.openedAs} />
          </span>
        )}
        {database && <Env env={database.environment} />}
        <span class="kind">
          <T text={classWord[tab.key.class] ?? tab.key.class} />
        </span>
        {unit && <UnitWord unit={unit} unconfirmed={standing.unconfirmed} seconds />}
        {unit?.mark?.at && unit.mark.kind !== "read" && (
          <span class="quiet">read {hhmmss(unit.mark.at)}</span>
        )}
        {database && database.identity !== "matching" && <StateWord word={identityWord[database.identity]} />}
        {tab.busy && (
          <span class="st t-info">
            <span class="g">◌</span>reading
          </span>
        )}
      </div>
      <div class="ohead-actions">
        <Btn cls="small" about={tab.title} onClick={openDetailsOfTab}>
          Details
        </Btn>
        <Btn cls="small" about={tab.title} onClick={() => void readObject(tab)}>
          Refresh
        </Btn>
      </div>
    </div>
  );
}

function SubTab(props: { label: string; on: boolean; onClick: () => void }) {
  return (
    <button
      type="button"
      role="tab"
      aria-selected={props.on}
      aria-controls="object-view"
      class={props.on ? "on" : ""}
      onClick={props.onClick}
    >
      {props.label}
    </button>
  );
}

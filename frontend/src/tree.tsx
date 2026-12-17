// The explorer: connections, databases, schemas and objects in one flat,
// virtualised list. State words and reasons come from the core.
import { changed, conn, dbKey, isUnconfirmed, state, type State } from "./store";
import { CONNECTIONS, connectionsUnconfirmed, refetchConnections } from "./heldViews";
import { rowDomId } from "./domids";
import { hhmm, vis } from "./text";
import type { ConnectionView, DatabaseView } from "./types";
import { Btn, Chip, Env, Id, OutdatedBanner, StateWord, T, TLSBadge, UnitWord } from "./ui";
import { VList } from "./vlist";
import { availabilityWord, classWord, connectionWord, counted, identityWord, openingWord } from "./words";
import { connect, editConnection, newConnection } from "./connectionActions";
import { reviewCertificate } from "./certificateActions";
import { expandDb, loadNames, toggle } from "./nameActions";
import { openChangedDatabases } from "./databaseActions";
import { openFound } from "./lookupActions";
import { dbNote, flatten, nameColumnWidths, rowReasons, schemaTitle, type Row } from "./treerows";

/** Row height in pixels; matches --row-height in styles.css. */
const ROW_HEIGHT = 24;

export function Explorer(props: { appState: State }) {
  const appState = props.appState;
  const rows = flatten(appState);
  let idx = rows.findIndex((row) => row.node === appState.selected);
  if (idx < 0 && rows.length) idx = -1;

  const move = (to: number) => {
    if (!rows.length) return;
    const index = Math.max(0, Math.min(rows.length - 1, to));
    state.selected = rows[index].node;
    changed();
  };
  const onKey = (e: KeyboardEvent) => {
    const row = idx >= 0 ? rows[idx] : undefined;
    const page = 15;
    switch (e.key) {
      case "ArrowDown":
        move(idx + 1);
        break;
      case "ArrowUp":
        move(idx < 0 ? 0 : idx - 1);
        break;
      case "Home":
        move(0);
        break;
      case "End":
        move(rows.length - 1);
        break;
      case "PageDown":
        move(idx + page);
        break;
      case "PageUp":
        move(idx - page);
        break;
      case "ArrowRight":
        if (!row) {
          move(0);
          break;
        }
        if (
          (row.kind === "conn" || row.kind === "db" || row.kind === "schema") &&
          !state.expanded.has(row.node)
        ) {
          if (row.kind === "db") void expandDb(row.c.profile.id, row.d.id);
          else {
            state.expanded.add(row.node);
            changed();
          }
        } else move(idx + 1);
        break;
      case "ArrowLeft":
        if (!row) break;
        if (state.expanded.has(row.node)) {
          state.expanded.delete(row.node);
          changed();
          break;
        }
        for (let i = idx - 1; i >= 0; i--)
          if (rows[i].depth < row.depth) {
            move(i);
            break;
          }
        break;
      case "Enter":
        if (row) activateRow(row);
        break;
      default:
        return;
    }
    e.preventDefault();
  };

  return (
    <aside class="explorer" aria-label="Explorer">
      <div class="explorer-head">
        <label class="filter">
          <span>filter</span>
          <input
            id="filter"
            type="search"
            spellcheck={false}
            autocomplete="off"
            value={appState.filter}
            placeholder="loaded names"
            onInput={(e) => {
              state.filter = (e.currentTarget as HTMLInputElement).value;
              changed();
            }}
            onKeyDown={(e) => {
              if (e.key === "ArrowDown" || e.key === "Enter") {
                e.preventDefault();
                document.getElementById("tree")?.focus();
                if (idx < 0) move(0);
              }
            }}
          />
        </label>
        <Btn cls="small" onClick={newConnection} title="New connection">
          +
        </Btn>
        <Btn
          cls="small"
          about="connection list"
          onClick={() => void refetchConnections()}
          title="Refresh the list (no reads)"
        >
          Refresh
        </Btn>
      </div>
      <OutdatedBanner view={CONNECTIONS} />
      {appState.filter && (
        <div class="filter-note">
          Filter covers loaded names only. Search ({appState.info?.platform.modifier ?? "Ctrl"}+K) states what
          it covers.
        </div>
      )}
      <VList
        id="tree"
        role="tree"
        label="Connections and databases"
        cls="tree"
        tabIndex={0}
        style={nameColumnWidths(rows)}
        count={rows.length}
        rowH={ROW_HEIGHT}
        keyOf={(i) => rows[i].node}
        active={idx >= 0 ? rowDomId(rows[idx].node) : undefined}
        scrollTo={idx}
        render={(i) => <RowView row={rows[i]} selected={i === idx} appState={appState} />}
        onKeyDown={onKey}
        onFocus={() => {
          state.area = "tree";
          if (idx < 0 && rows.length) move(0);
          else changed();
        }}
      />
      {!appState.conns.length && appState.started && (
        <div class="quiet pad">
          No connections. <Btn onClick={newConnection}>New connection</Btn>
        </div>
      )}
      {appState.conns.length > 0 && (
        <div class="explorer-foot quiet">
          {counted(appState.conns.length, "connection")} · {counted(rows.length, "row")}
        </div>
      )}
      {editHint(appState)}
    </aside>
  );
}

function RowView(props: { row: Row; selected: boolean; appState: State }) {
  const { row, appState } = props;
  const exp = appState.expanded.has(row.node);
  const twisty = (has: boolean) => (
    <span class="twisty" aria-hidden="true">
      {has ? (exp ? "▾" : "▸") : ""}
    </span>
  );
  const common = {
    id: rowDomId(row.node),
    role: "treeitem" as const,
    "aria-level": row.depth + 1,
    "aria-selected": props.selected,
    "aria-expanded": row.kind === "conn" || row.kind === "db" || row.kind === "schema" ? exp : undefined,
    class: `trow k-${row.kind} d${row.depth} ${props.selected ? "sel" : ""}`,
    onClick: () => {
      state.selected = row.node;
      state.area = "tree";
      changed();
    },
    onDblClick: () => activateRow(row),
  };
  switch (row.kind) {
    case "conn": {
      const connection = row.c;
      const addr = `${connection.profile.host}:${connection.profile.port}`;
      return (
        <div {...common}>
          {twisty(true)}
          <span class="name">
            <Chip profile={connection.profile} badge={false} />
          </span>
          <TLSBadge profile={connection.profile} />
          <StateWord word={connectionWord(connection, connectionsUnconfirmed())} />
          <span class="note conn-note">
            <span class="id addr">{vis(addr)}</span>{" "}
            <T text={connection.server?.principal || connection.profile.user} cls="id" />
            {connection.transport !== "connected" && connection.since && (
              <span> since {hhmm(connection.since)}</span>
            )}
            {connection.message && (
              <>
                {" "}
                · <T text={connection.message} />
              </>
            )}
            {connection.needsPassword && connection.transport !== "connected" && (
              <span class="st t-info"> · password needed</span>
            )}
          </span>
          <span class="acts">
            <ConnectionActions connection={connection} />
          </span>
        </div>
      );
    }
    case "db": {
      const rowDatabase = row.d;
      const place = `${rowDatabase.name} on ${row.c.profile.label}`;
      const busy = appState.namesBusy.has(dbKey(row.c.profile.id, rowDatabase.id));
      const retry =
        rowDatabase.read.allow &&
        rowDatabase.show.allow &&
        !rowDatabase.opening &&
        (rowDatabase.availability !== "online" ||
          rowDatabase.names.state === "stale" ||
          rowDatabase.names.state === "failed");
      return (
        <div {...common}>
          {twisty(true)}
          <span class="name">
            <Id text={rowDatabase.name} />
          </span>
          <Env env={rowDatabase.environment} />
          <span class="state">
            {dbState(rowDatabase, row.view)}
            {busy && (
              <span class="st t-info">
                <span class="g">◌</span>loading
              </span>
            )}
          </span>
          <span class="note">
            <T text={dbNote(rowDatabase)} tip />
          </span>
          <span class="acts">
            {rowDatabase.identity === "changed" && (
              <Btn
                tab={-1}
                cls="small warn"
                about={place}
                onClick={() => openChangedDatabases(row.c.profile.id)}
              >
                Review
              </Btn>
            )}
            {retry && (
              <Btn
                tab={-1}
                cls="small"
                about={place}
                onClick={() => void loadNames(row.c.profile.id, rowDatabase.id)}
              >
                Retry
              </Btn>
            )}
          </span>
        </div>
      );
    }
    case "schema":
      return (
        <div {...common}>
          {twisty(true)}
          <span class="name">
            {row.name ? <Id text={row.name} /> : <span class="quiet">{schemaTitle(row.name)}</span>}
          </span>
          <span class="note quiet">{counted(row.count, "object")}</span>
        </div>
      );
    case "obj": {
      const objectRow = row.o;
      const note = objectRow.mark?.kind && objectRow.mark.kind !== "read" ? rowReasons(objectRow) : "";
      return (
        <div {...common}>
          {twisty(false)}
          <span class="name">
            <Id text={objectRow.object.name} />
          </span>
          <span class="kind">
            <T text={classWord[objectRow.object.key.class] ?? objectRow.object.key.class} />
          </span>
          <span class="state">
            <UnitWord
              unit={objectRow.state === "not-loaded" ? { state: "not-loaded" } : objectRow}
              unconfirmed={isUnconfirmed(row.view)}
            />
          </span>
          <span class="note">
            <T text={note} tip />
          </span>
        </div>
      );
    }
    case "info":
      return (
        <div {...common}>
          {twisty(false)}
          <span class={`info t-${row.tone}`}>
            <T text={row.text} tip />
          </span>
          {row.run && (
            <span class="acts">
              <Btn tab={-1} cls="small" about={row.runAbout} onClick={row.run}>
                {row.runLabel ?? "Run"}
              </Btn>
            </span>
          )}
        </div>
      );
    case "notread":
      return (
        <div {...common}>
          {twisty(false)}
          <span class="info quiet">
            not read in this version:{" "}
            {row.items.map((k, i) => (
              <span key={i}>
                {i > 0 && ", "}
                {k.count >= 0 ? `${k.count} ` : "uncounted "}
                <T text={k.kind} />
                {k.note && (
                  <>
                    {" "}
                    (<T text={k.note} />)
                  </>
                )}
              </span>
            ))}
          </span>
        </div>
      );
  }
}

/** The next step for a connection. A changed certificate has only one: look at it. */
function ConnectionActions(props: { connection: ConnectionView }) {
  const { connection } = props;
  const { id, label } = connection.profile;
  if (connection.certificateChange) {
    return (
      <Btn
        tab={-1}
        cls="small warn"
        about={`changed certificate of ${label}`}
        onClick={() => reviewCertificate(id)}
      >
        Review
      </Btn>
    );
  }
  return (
    <>
      {connection.needsReview && (
        <Btn
          tab={-1}
          cls="small warn"
          about={`changed databases on ${label}`}
          onClick={() => openChangedDatabases(id)}
        >
          Review
        </Btn>
      )}
      {connection.transport !== "connected" && connection.transport !== "connecting" && (
        <Btn tab={-1} cls="small" about={label} onClick={() => void connect(id)}>
          {connection.transport === "disconnected" ? "Connect" : "Retry"}
        </Btn>
      )}
    </>
  );
}

export function activateRow(row: Row) {
  state.selected = row.node;
  switch (row.kind) {
    case "conn":
      if (row.c.certificateChange) {
        reviewCertificate(row.c.profile.id);
        return;
      }
      if (row.c.transport !== "connected" && row.c.transport !== "connecting") {
        void connect(row.c.profile.id);
        return;
      }
      toggle(row.node);
      return;
    case "db":
    case "schema":
      toggle(row.node);
      return;
    case "obj":
      void openFound(row.c.profile.id, row.o.object);
      return;
    case "info":
      row.run?.();
      return;
  }
}

function dbState(database: DatabaseView, view: string) {
  if (database.identity !== "matching") return <StateWord word={identityWord[database.identity]} />;
  if (database.opening && (database.availability === "unknown" || database.names.state === "not-loaded"))
    return <StateWord word={openingWord} />;
  if (database.availability !== "online") {
    return (
      <>
        <StateWord word={availabilityWord[database.availability]} />
        {database.engineState && database.availability === "not-ready" && (
          <T text={database.engineState} cls="engine" />
        )}
      </>
    );
  }
  return <UnitWord unit={database.names} unconfirmed={isUnconfirmed(view)} />;
}

function editHint(appState: State) {
  const r = appState.selected ? (JSON.parse(appState.selected) as string[]) : null;
  if (!r || r[0] !== "c") return null;
  return (
    <div class="explorer-foot">
      <Btn cls="small" about={conn(r[1])?.profile.label} onClick={() => editConnection(r[1])}>
        Edit connection
      </Btn>
    </div>
  );
}

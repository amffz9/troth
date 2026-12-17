// The page for databases that are not the ones seen before (design §3.3):
// what was remembered, what answers now, and accepting it.
import { OutdatedBand } from "./bands";
import { conn, type ChangedDatabasesTab } from "./store";
import type { ConnectionView, DatabaseEvidence, DatabaseView } from "./types";
import { Banner, Btn, Chip, Id, StateWord, T } from "./ui";
import { connectionWord, counted } from "./words";
import { CONNECTIONS, connectionsUnconfirmed } from "./heldViews";
import { acceptDatabases } from "./databaseActions";
import { refreshServer } from "./connectionActions";
import { dateTime, vis } from "./text";

export function ChangedDatabasesPanel(props: { tab: ChangedDatabasesTab }) {
  const { tab } = props;
  const connection = conn(tab.profile);
  if (!connection) return null;
  const different = (connection.databases ?? []).filter((database) => database.difference);
  return (
    <div class="changed-databases">
      <Header connection={connection} />
      <Banner error={tab.error} />
      <OutdatedBand view={CONNECTIONS} />
      {connection.transport === "connected" && connection.message && (
        <div class="banner t-warn">
          <span class="reason">
            <T text={connection.message} />
          </span>
        </div>
      )}
      {different.length === 0 ? (
        <p class="quiet pad">No database here is another one than before.</p>
      ) : (
        <p class="pad">
          {counted(different.length, "database")} on this server {different.length === 1 ? "has" : "have"} the
          name of one seen before, but {different.length === 1 ? "is" : "are"} not the same database. This is
          expected after a container was created anew or a database was restored. If it is not, another server
          may be answering. Nothing is read until you accept, and what was read from the earlier one is then
          dropped.
        </p>
      )}
      {different.map((database) => (
        <Difference key={database.id} tab={tab} database={database} />
      ))}
      {different.length > 1 && (
        <div class="afoot">
          <Btn
            id="accept-all"
            cls="primary"
            disabled={tab.busy}
            onClick={() => void acceptDatabases(tab, different)}
          >
            Accept all {different.length}
          </Btn>
        </div>
      )}
    </div>
  );
}

function Header(props: { connection: ConnectionView }) {
  const { profile } = props.connection;
  return (
    <div class="ohead">
      <span class="title">Changed databases on</span>
      <Chip profile={profile} />
      <span class="id">{vis(`${profile.host}:${profile.port}`)}</span>
      <StateWord word={connectionWord(props.connection, connectionsUnconfirmed())} />
      <span class="grow" />
      <Btn cls="small" about={profile.label} onClick={() => void refreshServer(profile.id)}>
        Read the server list again
      </Btn>
    </div>
  );
}

function Difference(props: { tab: ChangedDatabasesTab; database: DatabaseView }) {
  const { tab, database } = props;
  const { before, beforeSince, now } = database.difference!;
  const rows: Array<[string, (evidence: DatabaseEvidence) => string]> = [
    ["GUID", (evidence) => evidence.guid ?? "not visible"],
    ["Created", (evidence) => evidence.createDate],
    ["Server name", (evidence) => evidence.serverName || "not returned"],
  ];
  return (
    <section class="difference" aria-label={vis(database.name)}>
      <div class="difference-head">
        <Id text={database.name} />
        <Btn
          cls="small"
          about={database.name}
          disabled={tab.busy}
          onClick={() => void acceptDatabases(tab, [database])}
        >
          Accept
        </Btn>
      </div>
      <table class="grid">
        <thead>
          <tr>
            <th></th>
            <th>Before (since {dateTime(beforeSince)})</th>
            <th>Now</th>
          </tr>
        </thead>
        <tbody>
          {rows.map(([label, valueOf]) => (
            <tr key={label} class={valueOf(before) === valueOf(now) ? "" : "differs"}>
              <th>{label}</th>
              <td>
                <T text={valueOf(before)} cls="id" />
              </td>
              <td>
                <T text={valueOf(now)} cls="id" />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  );
}

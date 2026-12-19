// A database that is not the one seen before under its name (design §3.3): what
// was remembered beside what answers now, and accepting it.
import { acceptAll, openAttention } from "./databaseActions";
import { disconnect } from "./connectionActions";
import { dateTime } from "./text";
import type { ConnectionView, DatabaseEvidence, DatabaseView } from "./types";
import { Btn, T } from "./ui";
import { shownWait } from "./waits";
import { WaitView } from "./waitview";

export function DifferentDatabase(props: { connection: ConnectionView; database: DatabaseView }) {
  const { connection, database } = props;
  const { label, id } = connection.profile;
  const { before, beforeSince, now } = database.difference!;
  const others = (connection.databases ?? []).filter((other) => other.difference);
  const wait = shownWait({ profile: id });
  return (
    <section class="lead different" aria-label={`Another ${database.name}`}>
      <h2 class="fact">
        Another database answers to the name <T text={database.name} />
      </h2>
      <p class="quiet">
        This is expected after a container was created anew or a database was restored. If it is not, another
        server may be answering.
      </p>
      <table class="compare">
        <thead>
          <tr>
            <td />
            <th scope="col">Before</th>
            <th scope="col">Now</th>
          </tr>
        </thead>
        <tbody>
          <Evidence
            label={connection.profile.engine === "sqlserver" ? "GUID" : "Database identifier"}
            before={before}
            now={now}
            valueOf={({ guid }) => guid ?? "not visible"}
          />
          <Evidence
            label="Created"
            before={before}
            now={now}
            valueOf={({ createDate }) => dateTime(createDate)}
          />
          <Evidence
            label="Server name"
            before={before}
            now={now}
            valueOf={({ serverName }) => serverName || "not returned"}
          />
          {(before.note || now.note) && (
            <Evidence label="Note" before={before} now={now} valueOf={({ note }) => note || "none"} />
          )}
          <tr>
            <th scope="row">Data</th>
            <td>known since {dateTime(beforeSince)}, shown until you accept</td>
            <td>not read until you accept</td>
          </tr>
        </tbody>
      </table>
      <p>If you accept it, what was read from the earlier one is dropped. Nothing changes on the server.</p>
      <div class="actions">
        {wait ? (
          <WaitView wait={wait} />
        ) : (
          <>
            <Btn
              id="accept-database"
              about={database.name}
              onClick={() => void acceptAll(connection, [database])}
            >
              {`Accept the one created ${dateTime(now.createDate)}`}
            </Btn>
            {others.length > 1 && (
              <Btn onClick={openAttention}>{`Review all ${others.length} on ${label}`}</Btn>
            )}
            <Btn onClick={() => void disconnect(id)}>{`Disconnect ${label}`}</Btn>
          </>
        )}
      </div>
    </section>
  );
}

function Evidence(props: {
  label: string;
  before: DatabaseEvidence;
  now: DatabaseEvidence;
  valueOf: (evidence: DatabaseEvidence) => string;
}) {
  const [before, now] = [props.valueOf(props.before), props.valueOf(props.now)];
  return (
    <tr class={before === now ? "" : "differs"}>
      <th scope="row">{props.label}</th>
      <td class="code">
        <T text={before} />
      </td>
      <td class="code">
        <T text={now} />
      </td>
    </tr>
  );
}

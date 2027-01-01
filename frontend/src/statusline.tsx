// The status line: what is going on in the whole program, and nothing that is
// said elsewhere.
import { stopReadingDetails } from "./allDetails";
import { Icon } from "./icons";
import { dbKey } from "./ids";
import { openMenuUnder } from "./menu";
import { state, type State } from "./store";
import { attention, attentionCount } from "./attention";
import { openAttention } from "./databaseActions";
import { goToPlace } from "./navigation";
import { vis } from "./text";
import type { DatabaseView } from "./types";
import { T } from "./ui";
import { counted } from "./words";
import { Since } from "./waitview";

export function StatusLine(props: { appState: State }) {
  const { info } = props.appState;
  return (
    <footer class="status">
      <LookAt />
      <span class="grow" />
      <DetailsLoads appState={props.appState} />
      <Waits appState={props.appState} />
      {info?.demo && <span class="status-part">demo data</span>}
    </footer>
  );
}

/** How many things somebody should look at. While nothing is certain any more, it counts nothing. */
function LookAt() {
  const count = state.contactLost === undefined ? attentionCount() : 0;
  if (!count) return null;
  const { decide, broken } = attention();
  const isUrgent = decide.length + broken.length > 0;
  return (
    <button
      type="button"
      id="look-at"
      class={"status-part" + (isUrgent ? " t-warn" : "")}
      title="Open what to look at"
      onClick={openAttention}
    >
      {isUrgent && <Icon name="warn" />}
      {count} to look at
    </button>
  );
}

/** Each database whose details are all being read: how far that is, and a way to stop it. */
function DetailsLoads(props: { appState: State }) {
  const { conns, contactLost } = props.appState;
  if (contactLost !== undefined) return null; // how far it is now is not known
  return (
    <>
      {conns.flatMap(({ profile, databases }) =>
        (databases ?? []).map(
          (database) =>
            database.detailsLoad && (
              <DetailsLoad key={dbKey(profile.id, database.id)} profile={profile.id} database={database} />
            ),
        ),
      )}
    </>
  );
}

function DetailsLoad(props: { profile: string; database: DatabaseView }) {
  const { profile, database } = props;
  const { done, listed } = database.detailsLoad!;
  return (
    <span class="status-part details-load">
      <Icon name="waiting" cls="turning" />
      <span>
        Reading details of <T text={database.name} />
        {listed > 0 && `: ${done} of ${listed}`}
      </span>
      <button
        type="button"
        class="status-part"
        aria-label={`Stop reading details of ${vis(database.name)}`}
        onClick={() => void stopReadingDetails(profile, database.id)}
      >
        <Icon name="stop" />
        Stop
      </button>
    </span>
  );
}

/** Everything the window waits for. Choosing one goes to the place it is about. */
function Waits(props: { appState: State }) {
  const waits = props.appState.waits.filter((wait) => wait.shown);
  if (!waits.length) return null;
  const items = waits.map((wait) => ({
    label: wait.what,
    run: () => wait.place && goToPlace(wait.place),
    off: wait.place ? undefined : "It belongs to no place",
  }));
  return (
    <button
      type="button"
      id="waits"
      class="status-part"
      aria-haspopup="menu"
      onClick={(event) =>
        openMenuUnder(event.currentTarget, { head: { title: "Waiting for" }, groups: [items] })
      }
    >
      <Icon name="waiting" cls="turning" />
      Waiting for {counted(waits.length, "answer")}
      <Since since={Math.min(...waits.map((wait) => wait.since))} />
    </button>
  );
}

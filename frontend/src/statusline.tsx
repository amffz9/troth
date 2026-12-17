// The status line: what is going on in the whole program, and nothing that is
// said elsewhere.
import { Icon } from "./icons";
import { openMenuUnder } from "./menu";
import { state, type State } from "./store";
import { attention, attentionCount } from "./attention";
import { openAttention } from "./databaseActions";
import { goToPlace } from "./navigation";
import { counted } from "./words";
import { Since } from "./waitview";

export function StatusLine(props: { appState: State }) {
  const { info } = props.appState;
  return (
    <footer class="status">
      <LookAt />
      <span class="grow" />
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

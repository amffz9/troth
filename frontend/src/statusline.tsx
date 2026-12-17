// The status line: what is going on in the whole program, and nothing that is
// said elsewhere.
import { Icon } from "./icons";
import { openMenuUnder } from "./menu";
import type { State } from "./store";
import { goToPlace } from "./navigation";
import { counted } from "./words";
import { Since } from "./waitview";

export function StatusLine(props: { appState: State }) {
  const { info } = props.appState;
  return (
    <footer class="status">
      <span class="grow" />
      <Waits appState={props.appState} />
      {info?.demo && <span class="status-part">demo data</span>}
    </footer>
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
      onClick={(event) => openMenuUnder(event.currentTarget, [items], { title: "Waiting for" })}
    >
      <Icon name="waiting" cls="turning" />
      Waiting for {counted(waits.length, "answer")}
      <Since since={Math.min(...waits.map((wait) => wait.since))} />
    </button>
  );
}

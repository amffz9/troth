// The page when nothing is open: what was open last, and how to find anything else.
import { Icon } from "./icons";
import { newConnection, newSQLiteConnection } from "./connectionActions";
import { choosePlace, newQuery } from "./queryActions";
import { openPalette } from "./palette";
import { openObject } from "./objectActions";
import { placeName } from "./places";
import { reopenClosed } from "./reopen";
import { objectTitle, type ObjectTab, type State, tabPlace } from "./store";
import { canReturnTo } from "./trail";
import { tabInFull } from "./tabtext";
import { Btn, T } from "./ui";
import { shownKeys } from "./words";

const MOST_LISTED = 5;

export function NothingOpen(props: { appState: State }) {
  const { appState } = props;
  const last = appState.closed.findLast(({ tab }) => canReturnTo(tab));
  const keys = [
    ["Ctrl+Shift+P", "Every action, by name"],
    ["Shift+F10", "The menu of whatever is selected"],
  ];
  return (
    <div class="empty-page">
      <div class="welcome-brand">
        <img width="56" height="56" src={new URL("./knot.png", import.meta.url).href} alt="" />
        <h2>Troth</h2>
      </div>
      <div class="welcome-actions">
        <button type="button" onClick={newConnection}>
          <Icon name="plug" />
          New connection<kbd>{shownKeys("Ctrl+N")}</kbd>
        </button>
        <button type="button" onClick={newSQLiteConnection}>
          <Icon name="folder" />
          Open SQLite file
        </button>
        {appState.conns.some((c) => c.databases?.length) && (
          <button type="button" onClick={() => choosePlace("New query in", (place) => newQuery(place))}>
            <Icon name="query" />
            New query
          </button>
        )}
        <button type="button" onClick={() => openPalette("search")}>
          <Icon name="search" />
          Search objects<kbd>{shownKeys("Ctrl+K")}</kbd>
        </button>
      </div>
      {last ? (
        <div class="actions">
          <Btn id="reopen" onClick={reopenClosed} title={shownKeys("Ctrl+Shift+T")}>
            <Icon name="history" />
            Reopen <T text={tabInFull(last.tab)} />
          </Btn>
        </div>
      ) : (
        <p>Choose a table in the explorer and press Enter.</p>
      )}
      <UsedLast appState={appState} />
      <table class="keys">
        <tbody>
          {keys.map(([key, what]) => (
            <tr key={key}>
              <td>
                <kbd>{shownKeys(key)}</kbd>
              </td>
              <td>{what}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function UsedLast(props: { appState: State }) {
  const newestFirst = [...props.appState.trail.steps].reverse();
  const objects = new Map<string, ObjectTab>();
  for (const tab of newestFirst) {
    if (tab.kind === "object" && canReturnTo(tab) && !objects.has(tab.id)) objects.set(tab.id, tab);
  }
  if (!objects.size) return null;
  return (
    <>
      <h3>Used last</h3>
      <ul>
        {[...objects.values()].slice(0, MOST_LISTED).map((tab) => (
          <li key={tab.id}>
            <button
              type="button"
              class="link"
              onClick={() => void openObject(tab.profile, tab.key, tab.schema, tab.name)}
            >
              <T text={objectTitle(tab)} />
            </button>{" "}
            <T text={placeName(tabPlace(tab)!)} cls="quiet" />
          </li>
        ))}
      </ul>
    </>
  );
}

// The page when nothing is open: what was open last, and how to find anything else.
import { openObject } from "./objectActions";
import { placeName } from "./places";
import { reopenClosed } from "./reopen";
import { objectTitle, type ObjectTab, type State, tabPlace } from "./store";
import { canReturnTo } from "./trail";
import { tabInFull } from "./tabtext";
import { Btn, T } from "./ui";

const MOST_LISTED = 5;

export function NothingOpen(props: { appState: State }) {
  const { appState } = props;
  const modifier = appState.info?.platform.modifier ?? "Ctrl";
  const last = appState.closed.findLast(({ tab }) => canReturnTo(tab));
  const keys = [
    [`${modifier}+K`, "Search names in every connection"],
    [`${modifier}+Shift+P`, "Every action, by name"],
    [`${modifier}+1`, "To the explorer"],
    ["F1", "Every action too"],
  ];
  return (
    <div class="empty-page">
      <h2>Nothing is open</h2>
      {last ? (
        <div class="actions">
          <Btn id="reopen" onClick={reopenClosed} title={`${modifier}+Shift+T`}>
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
                <kbd>{key}</kbd>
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

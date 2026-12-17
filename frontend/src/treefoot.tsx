// The foot of the explorer explains the mark on the selected row, with the
// next step. It is there only when it has something to say: a row in order
// needs no words, but a name that does not fit is written out.
import { useLayoutEffect, useState } from "preact/hooks";
import { connectionStep, databaseStep, type Step } from "./nextstep";
import { connectionState, databaseState } from "./states";
import type { State } from "./store";
import { qualifiedName } from "./text";
import { objectRowState, type Row, rowPlace } from "./treerows";
import { Btn, T } from "./ui";
import { shownWait } from "./waits";
import { WaitView } from "./waitview";

export function TreeFoot(props: { appState: State; row: Row | undefined; isOpen: boolean }) {
  const { row, isOpen } = props;
  const [isCut, setCut] = useState(false);
  // Whether the name fits is known only once the row is drawn.
  useLayoutEffect(() => {
    const name = document.querySelector("#tree .trow.sel .name");
    setCut(!!name && name.scrollWidth > name.clientWidth + 1);
  });
  if (!row) return null;
  // What is open explains itself on its page.
  const { why, step } = isOpen ? {} : explain(row);
  const wait = isOpen ? undefined : shownWait(rowPlace(row));
  if (!why && !wait && !isCut) return null;
  return (
    <div id="tree-foot" class="tree-foot" role="status" aria-label="About the selected row">
      {isCut && (
        <p class="full-name">
          <T text={fullName(row)} />
        </p>
      )}
      {why && (
        <p>
          <T text={why} />
        </p>
      )}
      {wait ? (
        <WaitView wait={wait} />
      ) : (
        step && (
          <div class="actions">
            <Btn about={fullName(row)} onClick={step.run}>
              {step.label}
            </Btn>
          </div>
        )
      )}
    </div>
  );
}

function explain(row: Row): { why?: string; step?: Step } {
  const { connection } = row;
  switch (row.kind) {
    case "conn": {
      const state = connectionState(connection);
      return state ? { why: state.why, step: connectionStep(connection) } : {};
    }
    case "db": {
      const state = databaseState(connection, row.database);
      return state ? { why: state.why, step: databaseStep(connection, row.database) } : {};
    }
    case "obj":
      return { why: objectRowState(row)?.why };
    case "note":
      return { why: row.text, step: row.database && databaseStep(connection, row.database) };
    default:
      return {};
  }
}

function fullName(row: Row): string {
  switch (row.kind) {
    case "conn":
      return row.connection.profile.label;
    case "db":
      return row.database.name;
    case "obj":
      return qualifiedName(row.object.object.schema, row.object.object.name);
    case "note":
      return row.database?.name ?? row.connection.profile.label;
    default:
      return row.title;
  }
}

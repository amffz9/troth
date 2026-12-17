// The panel at the right while a query is open: what Troth expects at the
// cursor, what it leaves out of the suggestions and why, and what it is not sure
// of. So a missing name can be told from one that does not exist.
import { useEffect, useState } from "preact/hooks";
import { textOf } from "./sqleditor";
import type { QueryTab } from "./store";
import { completionAt } from "./suggestions";
import type { Completion } from "./types";
import { IconButton, T } from "./ui";
import { toggleDetails } from "./windowactions";
import { counted } from "./words";

/** While somebody types, only the last place counts. */
const ASK_AFTER = 150;

export function WhySuggestions(props: { tab: QueryTab }) {
  const { tab } = props;
  const [answer, setAnswer] = useState<Completion | undefined>();
  const { editor } = tab;
  const cursor = editor.selection.main.head;
  useEffect(() => {
    let isWanted = true;
    const timer = window.setTimeout(async () => {
      const found = await completionAt(tab, textOf(tab), cursor);
      if (isWanted) setAnswer(found);
    }, ASK_AFTER);
    return () => {
      isWanted = false;
      window.clearTimeout(timer);
    };
  }, [tab, editor.doc, cursor]);
  return (
    <aside class="details" aria-label="Why these suggestions" tabIndex={-1} id="details">
      <div class="details-head">
        <h2>Why these suggestions</h2>
        <IconButton icon="close" label="Close" keys="Ctrl+I" onClick={toggleDetails} />
      </div>
      <div class="details-body" tabIndex={0}>
        {answer ? <Reasons answer={answer} /> : <p class="quiet">Nothing is known about this place yet.</p>}
      </div>
    </aside>
  );
}

function Reasons(props: { answer: Completion }) {
  const { expected, items, more, notes, left } = props.answer;
  const offered = (items?.length ?? 0) + more;
  return (
    <>
      <p>
        {expected ? (
          <>
            Expected at the cursor: <b>{expected}</b>.
          </>
        ) : (
          "Nothing is suggested here."
        )}{" "}
        {counted(offered, "suggestion")}.
      </p>
      {!!notes?.length && (
        <>
          <h3>Not certain</h3>
          <ul>
            {notes.map((note) => (
              <li key={note}>
                <T text={note} />
              </li>
            ))}
          </ul>
        </>
      )}
      {!!left?.length && (
        <>
          <h3>Left out</h3>
          <ul>
            {left.map(({ what, reason }) => (
              <li key={what}>
                <T text={what} cls="code" />
                <br />
                <T text={reason} />
              </li>
            ))}
          </ul>
        </>
      )}
      <p class="quiet">
        This comes from the structure that Troth holds. Nothing was sent to the server for it.
      </p>
    </>
  );
}

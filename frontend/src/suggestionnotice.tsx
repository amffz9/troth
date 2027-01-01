// A strip across the top while a query that an AI assistant suggested waits.
// It shows the oldest one and how many more there are. It takes no focus and
// blocks nothing, and stays until each was opened or dismissed.
import { placeName } from "./places";
import type { State } from "./store";
import { assistantName, dismissSuggested, openSuggested, suggestedQueries } from "./suggestedQueries";
import type { MCPSuggestion } from "./types";
import { Btn, T } from "./ui";

export function SuggestionNotice(props: { appState: State }) {
  const waiting = suggestedQueries();
  if (!waiting.length) return null;
  const isOff = props.appState.contactLost !== undefined;
  const [oldest] = waiting;
  // With a key of its own each has new buttons, so a second press meant for
  // one never opens or dismisses the next.
  return (
    <div
      key={oldest.id}
      class="suggestion-notice"
      role="status"
      aria-label="Queries suggested by AI assistants"
    >
      <p>
        <Sentence suggestion={oldest} />
        {waiting.length > 1 && <> {waiting.length - 1} more after this.</>}
      </p>
      <Btn cls="primary" disabled={isOff} onClick={() => void openSuggested(oldest)}>
        Open
      </Btn>
      <Btn disabled={isOff} onClick={() => void dismissSuggested([oldest])}>
        Dismiss
      </Btn>
      {waiting.length > 1 && (
        <Btn disabled={isOff} onClick={() => void dismissSuggested(waiting)}>
          Dismiss all
        </Btn>
      )}
    </div>
  );
}

/** The assistant's words are set apart, so that none can turn or continue the sentence. */
function Sentence(props: { suggestion: MCPSuggestion }) {
  const { assistant, title, profile, database } = props.suggestion;
  return (
    <>
      <b>
        <bdi>
          <T text={assistantName(assistant)} />
        </bdi>
      </b>{" "}
      suggests a query for <T text={placeName({ profile, db: database })} />
      {title && (
        <>
          :{" "}
          <bdi>
            “<T text={title} />”
          </bdi>
        </>
      )}
      . Nothing runs unless you run it.
    </>
  );
}

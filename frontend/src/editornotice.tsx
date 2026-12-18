// A strip across the top while an editor waits for the user's approval, on
// every page but the settings, where the requests themselves are shown. It
// takes no focus and blocks nothing; "Later" puts it away until another
// request comes.
import { openEditorSettings, requestsOf, requestWords } from "./editorActions";
import { activeTab, changed, state, type State } from "./store";
import { Btn, T } from "./ui";
import { counted } from "./words";

export function EditorNotice(props: { appState: State }) {
  const requests = requestsOf(props.appState.editors.view);
  const fresh = requests.filter((request) => !props.appState.editorRequestsSeen.has(request.id));
  if (!fresh.length || activeTab()?.kind === "settings") return null;
  const later = () => {
    for (const request of requests) state.editorRequestsSeen.add(request.id);
    changed();
  };
  return (
    <div class="editor-notice" role="status" aria-label="Editors waiting for approval">
      <p>
        {requests.length === 1 ? (
          <T text={requestWords(requests[0])} />
        ) : (
          <>{counted(requests.length, "editor request")} wait for your approval.</>
        )}
      </p>
      <Btn id="editor-notice-review" cls="primary" onClick={openEditorSettings}>
        Review in Settings
      </Btn>
      <Btn onClick={later}>Later</Btn>
    </div>
  );
}

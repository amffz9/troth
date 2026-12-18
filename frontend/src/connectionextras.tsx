// Parts of the connection form that depend on the engine, and the settings of
// a connection's session and query texts. The core checks every value; these
// only show the fields that the engine has.
import { browseForFile, chooseEngine, engineOf, forgetQueries, keepQueryTexts } from "./connectionActions";
import type { ConnectionDraft, FormField } from "./connectionDraft";
import { Choice, Group, SelectField, TextField } from "./formfields";
import { keptTextsOf } from "./savedQueries";
import { changed, conn, type ConnectionTab, state } from "./store";
import { Btn, T } from "./ui";

type Set = (values: Partial<ConnectionDraft>) => void;
type Field = (name: FormField) => { id: string; refusal?: string };

/** The engine, chosen from those the program lists. */
export function EngineField(props: { tab: ConnectionTab }) {
  const { tab } = props;
  if (!state.engines.length) return null; // asked for when the form opened
  return (
    <SelectField
      id="conn-engine"
      label="Engine"
      value={engineOf(tab.draft.engine)?.id ?? tab.draft.engine}
      options={state.engines.map((engine) => ({ value: engine.id, label: engine.name }))}
      onChange={(id) => chooseEngine(tab, id)}
    />
  );
}

/** The path of the database file, typed or chosen in the system's dialog. */
export function FileField(props: { tab: ConnectionTab; set: Set; field: Field }) {
  const { tab, set, field } = props;
  return (
    <div class="field-row">
      <TextField
        {...field("file")}
        label="File"
        value={tab.draft.file}
        onInput={(file) => set({ file })}
        hint="The whole path of the database file. Troth opens it and never creates one."
      />
      <div class="form-field">
        <span class="label" aria-hidden="true">
          &nbsp;
        </span>
        <Btn id="conn-browse" onClick={() => void browseForFile(tab)}>
          Browse…
        </Btn>
      </div>
    </div>
  );
}

/** Whether the connection ends after some minutes without use. */
export function IdleGroup(props: { tab: ConnectionTab; set: Set; field: Field; fileBased: boolean }) {
  const { tab, set, field, fileBased } = props;
  const { idleMinutes } = tab.draft;
  const isOn = idleMinutes !== "";
  return (
    <Group title="When idle">
      <Choice
        type="checkbox"
        id="conn-idle-on"
        label="Disconnect when not used"
        explanation={
          "Troth disconnects after the minutes below in which nothing was asked of this connection. " +
          "It never does while a query runs, a transaction is open or a changed row waits for a commit." +
          (fileBased ? "" : " Saved credentials stay, and connecting again needs no password.")
        }
        checked={isOn}
        onChange={(on) => set({ idleMinutes: on ? "30" : "" })}
      />
      {isOn && (
        <TextField
          {...field("idle")}
          label="Minutes"
          value={idleMinutes}
          onInput={(typed) => set({ idleMinutes: typed })}
          numeric
          short
        />
      )}
    </Group>
  );
}

/** Whether the texts of its queries are kept, and forgetting those kept so far. */
export function QueryTextsGroup(props: { tab: ConnectionTab; set: Set }) {
  const { tab, set } = props;
  return (
    <Group title="Query texts">
      <Choice
        type="checkbox"
        id="conn-keep-queries"
        label="Keep the texts of its queries"
        explanation="Troth keeps the text of every query tab on disk, also of the tabs closed last, so that nothing is lost when it ends. Without this, no text of this connection's queries is written; open tabs keep theirs until they close."
        checked={!tab.draft.dontKeepQueries}
        onChange={(keeps) => set({ dontKeepQueries: !keeps })}
      />
      {tab.profile && <Forget tab={tab} profileId={tab.profile} />}
    </Group>
  );
}

/** The button, and in its place, until answered, what forgetting would do. */
function Forget(props: { tab: ConnectionTab; profileId: string }) {
  const { tab, profileId } = props;
  if (!tab.confirmForget)
    return (
      <p>
        <Btn
          id="forget-queries"
          onClick={() => {
            tab.confirmForget = true;
            changed();
          }}
        >
          Forget saved queries for this connection…
        </Btn>
      </p>
    );
  const { closing, closed, staying } = keptTextsOf(profileId);
  const count = closing.length + closed;
  const label = conn(profileId)?.profile.label ?? "";
  const stayWords = staying.length
    ? ` ${countOf(staying.length, "tab")} with a running statement or an open transaction ${staying.length === 1 ? "stays" : "stay"} open, with ${staying.length === 1 ? "its" : "their"} text.`
    : "";
  if (!count)
    return (
      <p class="forget-queries" role="status">
        <span class="quiet">
          Troth keeps no query texts of <T text={label} />.{stayWords}
        </span>{" "}
        <Btn id="keep-queries" onClick={() => keepQueryTexts(tab)}>
          Close
        </Btn>
      </p>
    );
  const parts = [
    closing.length
      ? `${countOf(closing.length, "open tab")}, which ${closing.length === 1 ? "closes" : "close"}`
      : "",
    closed ? `${countOf(closed, "closed one")}` : "",
  ].filter(Boolean);
  return (
    <p class="forget-queries" role="status">
      <span class="quiet">
        Forget {countOf(count, "query text")} of <T text={label} />: {parts.join(" and ")}. They cannot be
        opened again. Texts of other connections stay.{stayWords}
      </span>{" "}
      <Btn id="keep-queries" onClick={() => keepQueryTexts(tab)}>
        Keep them
      </Btn>
      <Btn id="forget-queries-now" cls="danger" onClick={() => forgetQueries(tab, count)}>
        Forget them
      </Btn>
    </p>
  );
}

const countOf = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;

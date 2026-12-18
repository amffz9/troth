// The values of the placeholders of a query (@name, :name, ?), in fields beside
// its text. The program finds the placeholders and judges each value; the
// window only keeps what was typed, per tab and in memory alone, so a value is
// never saved with the text nor written anywhere.
import { invokeHeld } from "./bridge";
import { knownToProgram } from "./queryActions";
import { onSelectionChange, selectionOf, textOf } from "./sqleditor";
import { changed, isOpen, type QueryTab } from "./store";
import type { ParameterView } from "./types";
import { T } from "./ui";

const valuesOf = new WeakMap<QueryTab, Map<string, string>>();
const shownOf = new WeakMap<QueryTab, ParameterView>();
const timers = new WeakMap<QueryTab, number>();

/** Long enough that typing a name does not ask for every letter. */
const PAUSE = 200;

/** The values typed for a tab, by the names of the placeholders. Empty fields are left out. */
export function parameterValues(tab: QueryTab): Record<string, string> {
  return Object.fromEntries([...(valuesOf.get(tab) ?? [])].filter(([, value]) => value.trim() !== ""));
}

/** Asks the program again soon which placeholders the text that would run has. */
export function followParameters(tab: QueryTab, at = PAUSE) {
  window.clearTimeout(timers.get(tab));
  timers.set(
    tab,
    window.setTimeout(() => void fetchParameters(tab), at),
  );
}

onSelectionChange((tab) => followParameters(tab));

async function fetchParameters(tab: QueryTab) {
  const query = await knownToProgram(tab);
  if (query === undefined || !isOpen(tab)) return;
  const input = { text: textOf(tab), ...selectionOf(tab), values: parameterValues(tab) };
  const reply = await invokeHeld<ParameterView>("queryParameters", { query, input });
  if (!reply.value || input.text !== textOf(tab)) return; // it has changed meanwhile, and is asked again
  shownOf.set(tab, reply.value);
  changed();
}

/** Puts the focus into the first field without a usable value. Returns whether there is one. */
export function focusMissingParameter(tab: QueryTab): boolean {
  const missing = (shownOf.get(tab)?.parameters ?? []).findIndex((one) => !one.given || one.problem);
  if (missing < 0) return false;
  document.getElementById(`parameter-${missing}`)?.focus();
  return true;
}

export function QueryParameters(props: { tab: QueryTab }) {
  const { tab } = props;
  const parameters = shownOf.get(tab)?.parameters ?? [];
  if (!parameters.length) return null;
  const values = valuesOf.get(tab) ?? new Map<string, string>();
  valuesOf.set(tab, values);
  return (
    <aside class="query-parameters" aria-label="Values of the placeholders">
      <h3>Values</h3>
      <p class="quiet">As SQL: 42, 'text', N'text', NULL, 0x0A. Kept only while Troth is open.</p>
      {parameters.map(({ name, problem }, i) => (
        <label key={name} class={problem ? "has-problem" : ""}>
          <T text={name} cls="id" />
          <input
            id={`parameter-${i}`}
            type="text"
            spellcheck={false}
            autocomplete="off"
            placeholder="no value yet"
            value={values.get(name) ?? ""}
            aria-invalid={!!problem}
            aria-describedby={problem ? `parameter-problem-${i}` : undefined}
            onInput={(event) => {
              values.set(name, event.currentTarget.value);
              followParameters(tab);
            }}
          />
          {problem && (
            <span id={`parameter-problem-${i}`} class="t-bad">
              <T text={problem} />
            </span>
          )}
        </label>
      ))}
    </aside>
  );
}

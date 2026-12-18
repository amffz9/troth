// Small forms below a result, in the page and not over it: the values of a new
// row, and the table that INSERT statements name. Enter sends, Escape closes.
import { dottedName } from "./text";
import type { ComponentChildren } from "preact";
import { actionsFor, addingIn, finishAdding, NO_ROW, stopAdding } from "./resultactions";
import { stopAskingForTable, tableGiven, tableWantedIn } from "./resultexport";
import { changed, type QueryTab } from "./store";
import type { QueryRun } from "./types";
import { Btn, T } from "./ui";

export function ResultForms(props: { tab: QueryTab; run: QueryRun; index: number }) {
  return (
    <>
      <NewRow {...props} />
      <InsertTable tab={props.tab} />
    </>
  );
}

function Form(props: {
  label: string;
  onSend: () => void;
  onClose: () => void;
  children: ComponentChildren;
}) {
  return (
    <form
      class="result-form"
      aria-label={props.label}
      onSubmit={(event) => {
        event.preventDefault();
        props.onSend();
      }}
      onKeyDown={(event) => {
        if (event.key !== "Escape") return;
        props.onClose();
        event.preventDefault();
        event.stopPropagation();
      }}
    >
      {props.children}
    </form>
  );
}

function NewRow(props: { tab: QueryTab; run: QueryRun; index: number }) {
  const { tab, run, index } = props;
  const adding = addingIn(tab);
  if (!adding || adding.run !== run.number || adding.result !== index) return null;
  const columns = actionsFor(tab, run, index, NO_ROW)?.new ?? [];
  const source = run.results?.[index]?.source;
  return (
    <Form label="A new row" onSend={() => void finishAdding(tab)} onClose={() => stopAdding(tab)}>
      <b>
        A new row of <T text={source ? dottedName(source.object) : ""} />
      </b>
      <span class="quiet">An empty field is left out, so the server fills it in.</span>
      <div class="result-form-fields">
        {columns.map((column, i) => {
          const value = adding.values.get(column.column) ?? { column: column.column, text: "", null: false };
          const set = (change: Partial<typeof value>) => {
            adding.values.set(column.column, { ...value, ...change });
            changed();
          };
          return (
            <label key={column.column}>
              <span>
                <T text={column.name} cls="id" /> <T text={column.type} cls="quiet" />
              </span>
              <input
                id={`new-row-${i}`}
                type="text"
                spellcheck={false}
                autocomplete="off"
                value={value.text}
                disabled={value.null}
                placeholder={column.default ? "its default" : column.nullable ? "NULL" : ""}
                onInput={(event) => set({ text: event.currentTarget.value })}
              />
              {column.nullable && (
                <span class="result-form-null">
                  <input
                    type="checkbox"
                    checked={value.null}
                    onChange={(event) => set({ null: event.currentTarget.checked })}
                  />{" "}
                  NULL
                </span>
              )}
            </label>
          );
        })}
      </div>
      <span>
        <button type="submit" class="btn primary">
          Add the row
        </button>{" "}
        <Btn onClick={() => stopAdding(tab)}>Cancel</Btn>
      </span>
    </Form>
  );
}

function InsertTable(props: { tab: QueryTab }) {
  const { tab } = props;
  const wanted = tableWantedIn(tab);
  if (!wanted) return null;
  return (
    <Form
      label="The table of the INSERT statements"
      onSend={() => tableGiven(tab)}
      onClose={() => stopAskingForTable(tab)}
    >
      <label>
        <b>Table for the INSERT statements</b>{" "}
        <span class="quiet">This result is not known to be the rows of one table.</span>
        <input
          id="insert-table"
          type="text"
          spellcheck={false}
          autocomplete="off"
          placeholder="dbo.Orders"
          value={wanted.text}
          onInput={(event) => {
            wanted.text = event.currentTarget.value;
            changed();
          }}
        />
      </label>
      <span>
        <button type="submit" class="btn primary">
          {wanted.to === "file" ? "Export" : "Copy"}
        </button>{" "}
        <Btn onClick={() => stopAskingForTable(tab)}>Cancel</Btn>
      </span>
    </Form>
  );
}

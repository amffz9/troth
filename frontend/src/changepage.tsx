// The page of a change of structure: the form, then the plan to review, then
// how the run ended. The target, effect and warnings are visible before the SQL.
import {
  changeOperation,
  columnsOfTable,
  copyScript,
  editAgain,
  heldTables,
  isReviewed,
  openInQuery,
  review,
  loadOptions,
  runPlan,
} from "./changeActions";
import { type ChangeDraft, type DraftColumn, emptyColumn, needsNoInput, toggled } from "./changedraft";
import { Band } from "./bands";
import { Choice, Group, SelectField, TextField } from "./formfields";
import { type ChangeTab, changed } from "./store";
import { qualifiedName } from "./text";
import type { ChangeKind, ChangeOptions, ChangeProblem, OutcomeState, PlanView } from "./types";
import { Btn, T } from "./ui";
import { shownWait } from "./waits";
import { WaitView } from "./waitview";
import type { Tone } from "./words";

export function ChangePage(props: { tab: ChangeTab }) {
  const { tab } = props;
  const { options, plan } = tab;
  const reviewed = isReviewed(tab);
  return (
    <>
      {tab.error && (
        <Band tone="bad">
          <T text={tab.error} />
        </Band>
      )}
      {options?.refused && !tab.outcome && (
        <Band tone="warn">
          <T text={options.refused} />
        </Band>
      )}
      <form
        class="page change connform"
        autocomplete="off"
        noValidate
        onSubmit={(event) => {
          event.preventDefault();
          if (!reviewed) void review(tab);
        }}
      >
        <h2 class="change-title">{reviewed ? "Review change" : <T text={tab.title} />}</h2>
        {options && !reviewed && <Where options={options} plan={plan} />}
        {options && <Support tab={tab} options={options} />}
        {options && !reviewed && <Form tab={tab} options={options} />}
        {plan && !reviewed && <Problems tab={tab} plan={plan} />}
        {reviewed && plan && <Review tab={tab} plan={plan} />}
        <Dock tab={tab} />
      </form>
    </>
  );
}

/** The database and connection the change is for, as the program names them. */
function Where(props: { options: ChangeOptions; plan?: PlanView; review?: boolean }) {
  const { options, plan } = props;
  return (
    <span class={props.review ? undefined : "change-where"}>
      <T text={plan?.database ?? options.database} cls="code" /> on{" "}
      <T text={plan?.connection ?? options.connection} />
      {plan?.server && (
        <>
          {" "}
          on server <T text={plan.server} cls="code" />
        </>
      )}
      , <T text={options.engineName} />
    </span>
  );
}

/** What the engine does with this kind of change, when it is not simply run. */
function Support(props: { tab: ChangeTab; options: ChangeOptions }) {
  const support = props.options.operations?.find((one) => one.kind === props.tab.draft.kind);
  if (!support?.note) return null;
  return <p class="field-hint change-support">{support.note}</p>;
}

// ---- the form ------------------------------------------------------------------

const fieldId = (field: string) => "chg-" + field.replaceAll(".", "-");

function problemOf(tab: ChangeTab, field: string): string | undefined {
  return tab.plan?.problems.find((problem) => problem.field === field)?.text;
}

/** The fields that the form of a kind of change shows a refusal at. */
const fieldsOf: Partial<Record<ChangeKind, RegExp>> = {
  "create-table":
    /^(schema|name|columns|primaryKey|columns\.\d+\.(name|type|default|nullable|identity|seed|increment))$/,
  "add-column": /^(name|type|default|nullable|identity|seed|increment)$/,
  "alter-column": /^(type|default|nullable|addIdentity|seed|increment)$/,
  "rename-table": /^newName$/,
  "rename-column": /^newName$/,
  "add-primary-key": /^(name|columns)$/,
  "add-unique": /^(name|columns)$/,
  "add-foreign-key": /^(name|columns|refSchema|refTable|refColumns)$/,
  "add-check": /^(name|expression)$/,
  "create-index": /^(name|columns|include|filter)$/,
};

/** Problems that belong to no field of the form. */
function Problems(props: { tab: ChangeTab; plan: PlanView }) {
  const shown = fieldsOf[props.tab.draft.kind];
  const loose = props.plan.problems.filter((problem) => !problem.field || !shown?.test(problem.field));
  if (!loose.length) return null;
  return (
    <div class="change-problems" role="alert">
      {loose.map((problem: ChangeProblem, i) => (
        <p class="refusal" key={i}>
          <T text={problem.text} />
        </p>
      ))}
    </div>
  );
}

function Form(props: { tab: ChangeTab; options: ChangeOptions }) {
  const { tab, options } = props;
  const { draft } = tab;
  const set = (values: Partial<ChangeDraft>) => {
    Object.assign(draft, values);
    changed();
  };
  const field = (name: string) => ({ id: fieldId(name), refusal: problemOf(tab, name) });
  const columns = columnsOfTable(tab) ?? [];
  const lists = (
    <>
      <datalist id="chg-types">
        {(options.types ?? []).map((type) => (
          <option key={type} value={type} />
        ))}
      </datalist>
      <datalist id="chg-schemas">
        {options.schemas.map((schema) => (
          <option key={schema} value={schema} />
        ))}
      </datalist>
    </>
  );
  const nameField = (label: string, hint = "Leave it empty, and Troth names it.") => (
    <TextField
      {...field("name")}
      label={label}
      value={draft.name}
      onInput={(name) => set({ name })}
      hint={hint}
    />
  );
  let body;
  switch (draft.kind) {
    case "create-table":
      body = (
        <>
          <Group title="Table">
            <div class="field-row">
              {options.features.schemas && (
                <TextField
                  {...field("schema")}
                  label="Schema"
                  value={draft.schema}
                  list="chg-schemas"
                  onInput={(schema) => set({ schema })}
                />
              )}
              <TextField
                {...field("name")}
                label="Name"
                value={draft.name}
                onInput={(name) => set({ name })}
              />
            </div>
          </Group>
          <Group title="Columns">
            {problemOf(tab, "columns") && (
              <p class="refusal" id={fieldId("columns")}>
                <T text={problemOf(tab, "columns")} />
              </p>
            )}
            {draft.columns.map((column, i) => (
              <ColumnFields
                key={i}
                tab={tab}
                options={options}
                column={column}
                prefix={`columns.${i}.`}
                onRemove={
                  draft.columns.length > 1
                    ? () =>
                        set({
                          columns: draft.columns.filter((_, j) => j !== i),
                          primaryKey: draft.primaryKey.filter((item) => item !== column),
                        })
                    : undefined
                }
              />
            ))}
            <div class="actions">
              <Btn onClick={() => set({ columns: [...draft.columns, emptyColumn()] })}>Add a column</Btn>
            </div>
          </Group>
          <Group title="Primary key">
            <ColumnChoices
              id="primaryKey"
              refusal={problemOf(tab, "primaryKey")}
              names={draft.columns
                .map((_, i) => String(i))
                .filter((key) => draft.columns[Number(key)].name.trim())}
              labelFor={(key) => draft.columns[Number(key)].name.trim()}
              chosen={draft.primaryKey.map((column) => String(draft.columns.indexOf(column)))}
              onChange={(keys) => set({ primaryKey: keys.map((key) => draft.columns[Number(key)]) })}
              none="Name the columns first."
            />
          </Group>
        </>
      );
      break;
    case "add-column":
      body = (
        <Group title="Column">
          <ColumnFields tab={tab} options={options} column={draft.columns[0]} prefix="" />
        </Group>
      );
      break;
    case "alter-column":
      body = (
        <Group title={`Column ${draft.column}`}>
          <ColumnFields tab={tab} options={options} column={draft.columns[0]} prefix="" alter />
        </Group>
      );
      break;
    case "rename-table":
    case "rename-column":
      body = (
        <Group title={draft.kind === "rename-table" ? "Table" : `Column ${draft.column}`}>
          <TextField
            {...field("newName")}
            label="New name"
            value={draft.newName}
            onInput={(newName) => set({ newName })}
          />
        </Group>
      );
      break;
    case "add-primary-key":
    case "add-unique":
      body = (
        <Group title="Key">
          <ColumnChoices
            id="columns"
            refusal={problemOf(tab, "columns")}
            names={columns}
            chosen={draft.keyColumns}
            onChange={(keyColumns) => set({ keyColumns })}
          />
          {nameField("Name")}
        </Group>
      );
      break;
    case "add-foreign-key":
      body = <ForeignKeyFields tab={tab} options={options} columns={columns} />;
      break;
    case "add-check":
      body = (
        <Group title="Check">
          <TextField
            {...field("expression")}
            label="Condition"
            value={draft.expression}
            onInput={(expression) => set({ expression })}
            hint="Every row must meet it, as written in the engine's SQL."
          />
          {nameField("Name")}
        </Group>
      );
      break;
    case "create-index":
      body = (
        <>
          <Group title="Index">
            <ColumnChoices
              id="columns"
              refusal={problemOf(tab, "columns")}
              names={columns}
              chosen={draft.keyColumns}
              onChange={(keyColumns) => set({ keyColumns })}
              descending={options.features.descending ? draft.descending : undefined}
              onDescending={(descending) => set({ descending })}
            />
            <Choice
              type="checkbox"
              id={fieldId("unique")}
              label="Unique"
              explanation="No two rows may have the same values in these columns."
              checked={draft.unique}
              onChange={(unique) => set({ unique })}
            />
            {nameField("Name")}
          </Group>
          {options.features.include && (
            <Group title="Included columns (INCLUDE)">
              <ColumnChoices
                id="include"
                refusal={problemOf(tab, "include")}
                names={columns.filter((column) => !draft.keyColumns.includes(column))}
                chosen={draft.include}
                onChange={(include) => set({ include })}
                none="Every column is a key column."
              />
            </Group>
          )}
          {options.features.filter && (
            <Group title="Filter">
              <TextField
                {...field("filter")}
                label="Only rows where"
                value={draft.filter}
                onInput={(filter) => set({ filter })}
                hint="Leave it empty for every row."
              />
            </Group>
          )}
        </>
      );
      break;
    default:
      body = null; // a drop: its plan is all there is
  }
  return (
    <div class="change-form">
      {lists}
      {body}
    </div>
  );
}

function ColumnFields(props: {
  tab: ChangeTab;
  options: ChangeOptions;
  column: DraftColumn;
  prefix: string;
  alter?: boolean;
  onRemove?: () => void;
}) {
  const { tab, options, column, prefix } = props;
  const set = (values: Partial<DraftColumn>) => {
    Object.assign(column, values);
    changed();
  };
  const field = (name: string) => ({ id: fieldId(prefix + name), refusal: problemOf(tab, prefix + name) });
  const identityField = props.alter ? "addIdentity" : prefix + "identity";
  const identityWord = options.features.identityFor || "identity";
  return (
    <div class="change-column">
      <div class="field-row">
        {!props.alter && (
          <TextField {...field("name")} label="Name" value={column.name} onInput={(name) => set({ name })} />
        )}
        <TextField
          {...field("type")}
          label="Type"
          value={column.type}
          list="chg-types"
          onInput={(type) => set({ type })}
        />
        <TextField
          {...field("default")}
          label="Default"
          value={column.default}
          onInput={(value) => set({ default: value })}
          hint="An expression, such as 0 or a function. Leave it empty for none."
        />
      </div>
      <Choice
        type="checkbox"
        id={fieldId(prefix + "nullable")}
        label="Allows NULL"
        checked={column.nullable}
        onChange={(nullable) => set({ nullable })}
      />
      {problemOf(tab, prefix + "nullable") && (
        <p class="refusal">
          <T text={problemOf(tab, prefix + "nullable")} />
        </p>
      )}
      {column.existingIdentity && (
        <p class="field-hint">This column already generates values ({identityWord}).</p>
      )}
      {options.features.identity && !column.existingIdentity && (
        <Choice
          type="checkbox"
          id={fieldId(identityField)}
          label={
            props.alter ? `Make it number new rows (${identityWord})` : `Numbers new rows (${identityWord})`
          }
          checked={column.identity}
          onChange={(identity) => set({ identity })}
        />
      )}
      {problemOf(tab, identityField) && (
        <p class="refusal">
          <T text={problemOf(tab, identityField)} />
        </p>
      )}
      {column.identity && (
        <div class="field-row">
          <TextField
            {...field("seed")}
            label="Starts at"
            value={column.seed}
            numeric
            short
            onInput={(seed) => set({ seed })}
          />
          <TextField
            {...field("increment")}
            label="Counts by"
            value={column.increment}
            numeric
            short
            onInput={(increment) => set({ increment })}
          />
        </div>
      )}
      {props.onRemove && (
        <div class="actions">
          <Btn about={column.name} onClick={props.onRemove}>
            Remove this column
          </Btn>
        </div>
      )}
    </div>
  );
}

/** Columns to choose, in the order they are chosen. */
function ColumnChoices(props: {
  labelFor?: (key: string) => string;
  id: string;
  names: string[];
  chosen: string[];
  onChange: (chosen: string[]) => void;
  refusal?: string;
  none?: string;
  descending?: string[];
  onDescending?: (descending: string[]) => void;
}) {
  const { names, chosen, descending } = props;
  return (
    <div class="change-choices" id={fieldId(props.id)} role="group" aria-label="Columns">
      {!names.length && (
        <p class="field-hint">
          {props.none ?? "The columns of this table are not held yet. Read the names first."}
        </p>
      )}
      {names.map((name) => {
        const place = chosen.indexOf(name);
        return (
          <div class="change-choice" key={name}>
            <Choice
              type="checkbox"
              label={props.labelFor?.(name) ?? name}
              explanation={place >= 0 && chosen.length > 1 ? `${place + 1} of ${chosen.length}` : undefined}
              checked={place >= 0}
              onChange={(on) => props.onChange(toggled(chosen, name, on))}
            />
            {descending && place >= 0 && (
              <Choice
                type="checkbox"
                label="Descending"
                checked={descending.includes(name)}
                onChange={(on) => props.onDescending?.(toggled(descending, name, on))}
              />
            )}
          </div>
        );
      })}
      {props.refusal && (
        <p class="refusal" role="alert">
          <T text={props.refusal} />
        </p>
      )}
    </div>
  );
}

function ForeignKeyFields(props: { tab: ChangeTab; options: ChangeOptions; columns: string[] }) {
  const { tab, options, columns } = props;
  const { draft } = tab;
  const set = (values: Partial<ChangeDraft>) => {
    Object.assign(draft, values);
    changed();
  };
  const field = (name: string) => ({ id: fieldId(name), refusal: problemOf(tab, name) });
  const tables = heldTables(tab);
  const schema = draft.refSchema;
  const target = tables.find(
    (table) => table.name === draft.refTable.trim() && (!options.features.schemas || table.schema === schema),
  );
  const actions = [
    { value: "", label: "Not given: the engine's default" },
    ...(options.features.actions ?? []).map((action) => ({ value: action, label: action })),
  ];
  /** The table pointed at is chosen: its primary key, if it has one, is what the key points at. */
  const chooseTable = (refTable: string) => {
    const chosen = tables.find(
      (table) => table.name === refTable.trim() && (!options.features.schemas || table.schema === schema),
    );
    set({ refTable, refColumns: chosen?.primary?.length ? [...chosen.primary] : draft.refColumns });
  };
  return (
    <>
      <datalist id="chg-tables">
        {tables
          .filter((table) => !options.features.schemas || table.schema === schema)
          .map((table) => (
            <option key={qualifiedName(table.schema, table.name)} value={table.name} />
          ))}
      </datalist>
      <datalist id="chg-ref-columns">
        {(target?.columns ?? []).map((column) => (
          <option key={column} value={column} />
        ))}
      </datalist>
      <Group title="From">
        <ColumnChoices
          id="columns"
          refusal={problemOf(tab, "columns")}
          names={columns}
          chosen={draft.keyColumns}
          onChange={(keyColumns) =>
            set({
              keyColumns,
              refColumns: keyColumns.map((name, i) => {
                const old = draft.keyColumns.indexOf(name);
                return draft.refColumns[old < 0 ? i : old] ?? "";
              }),
            })
          }
        />
      </Group>
      <Group title="To">
        <div class="field-row">
          {options.features.schemas && (
            <TextField
              {...field("refSchema")}
              label="Schema"
              value={schema}
              list="chg-schemas"
              onInput={(refSchema) => set({ refSchema })}
            />
          )}
          <TextField
            {...field("refTable")}
            label="Table"
            value={draft.refTable}
            list="chg-tables"
            onInput={chooseTable}
          />
        </div>
        {draft.keyColumns.map((column, i) => (
          <TextField
            key={column}
            id={fieldId(`refColumns.${i}`)}
            refusal={i === 0 ? problemOf(tab, "refColumns") : undefined}
            label={`${column} points at`}
            value={draft.refColumns[i] ?? ""}
            list="chg-ref-columns"
            onInput={(value) => {
              const refColumns = [...draft.refColumns];
              refColumns[i] = value;
              set({ refColumns });
            }}
          />
        ))}
        {!draft.keyColumns.length && problemOf(tab, "refColumns") && (
          <p class="refusal">
            <T text={problemOf(tab, "refColumns")} />
          </p>
        )}
      </Group>
      <Group title="Rules">
        <div class="field-row">
          <SelectField
            id={fieldId("onDelete")}
            label="When a row it points at is deleted"
            value={draft.onDelete}
            options={actions}
            onChange={(onDelete) => set({ onDelete })}
          />
          <SelectField
            id={fieldId("onUpdate")}
            label="When a value it points at changes"
            value={draft.onUpdate}
            options={actions}
            onChange={(onUpdate) => set({ onUpdate })}
          />
        </div>
        {nameFieldOf(tab, set)}
      </Group>
    </>
  );
}

function nameFieldOf(tab: ChangeTab, set: (values: Partial<ChangeDraft>) => void) {
  return (
    <TextField
      id={fieldId("name")}
      refusal={problemOf(tab, "name")}
      label="Name"
      value={tab.draft.name}
      onInput={(name) => set({ name })}
      hint="Leave it empty, and Troth names it."
    />
  );
}

// ---- the plan ------------------------------------------------------------------

const outcomeTone: Record<OutcomeState, Tone> = {
  committed: "ok",
  "partly-committed": "warn",
  "rolled-back": "warn",
  refused: "warn",
  unknown: "bad",
};
const outcomeWord: Record<OutcomeState, string> = {
  committed: "Committed",
  "partly-committed": "Partly committed",
  "rolled-back": "Rolled back",
  refused: "Refused",
  unknown: "Outcome unknown",
};

function commitBehavior(plan: PlanView) {
  if (!plan.steps.some((step) => step.role === "commit")) {
    return plan.mark === "script"
      ? "Commit behavior depends on the statements in this script."
      : "The server keeps each successful step as it runs.";
  }
  const extraSteps = plan.steps.some((step) => step.role === "change" && !step.inTransaction);
  return extraSteps
    ? "The script commits the transaction, then the server keeps each remaining step as it runs."
    : "The transaction commits automatically after the change succeeds.";
}

function lockBehavior(tab: ChangeTab, plan: PlanView) {
  const begins = plan.steps.some((step) => step.role === "begin");
  if (begins && tab.options?.engine === "sqlite") return "The transaction takes a database write lock.";
  if (begins && tab.table && (tab.options?.engine === "sqlserver" || tab.options?.engine === "postgres")) {
    return "An exclusive lock on the target table lasts until the transaction ends.";
  }
  return "The engine can lock affected objects while the change runs.";
}

function Review(props: { tab: ChangeTab; plan: PlanView }) {
  const { tab, plan } = props;
  const { outcome } = tab;
  return (
    <div class="change-review" tabIndex={-1} aria-labelledby="change-effect">
      {outcome && (
        <Band tone={outcomeTone[outcome.state]} cls="change-outcome">
          <strong>{outcomeWord[outcome.state]}.</strong> <T text={outcome.summary} />
          {outcome.refreshed && (
            <>
              {" "}
              <T text={outcome.refreshed} />
            </>
          )}
        </Band>
      )}
      {outcome && outcome.steps.length > 0 && (
        <ol class="change-steps">
          {outcome.steps.map((step, i) => (
            <li key={i}>
              <span class={`change-step-state state-${step.state}`}>{step.state.replace("-", " ")}</span>{" "}
              <T text={step.about} />
              {step.messages.map((message, j) => (
                <p class="field-hint" key={j}>
                  <T text={message} />
                </p>
              ))}
            </li>
          ))}
        </ol>
      )}
      <section class="change-summary" aria-labelledby="change-effect">
        <h3 id="change-effect">
          <T text={plan.title} />
        </h3>
        <dl>
          {tab.options && (
            <>
              <dt>Target</dt>
              <dd>
                <Where options={tab.options} plan={plan} review />
              </dd>
            </>
          )}
          <dt>Locks</dt>
          <dd>{lockBehavior(tab, plan)}</dd>
          <dt>Commit</dt>
          <dd>{commitBehavior(plan)}</dd>
        </dl>
      </section>
      {plan.warnings.length > 0 && (
        <div class="change-warnings" role="note">
          <h3>Warnings</h3>
          <ul>
            {plan.warnings.map((warning, i) => (
              <li key={i}>
                <T text={warning} />
              </li>
            ))}
          </ul>
        </div>
      )}
      {!plan.canRun && plan.noRun && !outcome && (
        <p class="change-norun">
          <T text={plan.noRun} />
        </p>
      )}
      <h3>SQL preview{plan.steps.length > 1 && <span class="quiet">, {plan.steps.length} steps</span>}</h3>
      <pre class="code wrap change-script">
        <T text={plan.script} ml />
      </pre>
      {plan.reverse && (
        <details class="change-reverse">
          <summary>A script that reverses it</summary>
          {plan.reverseNote && (
            <p class="field-hint">
              <T text={plan.reverseNote} />
            </p>
          )}
          <pre class="code wrap">
            <T text={plan.reverse} ml />
          </pre>
          <div class="actions">
            <Btn onClick={() => void copyScript(plan.reverse!)}>Copy this script</Btn>
            <Btn onClick={() => openInQuery(tab, plan.reverse!)}>Open it in a query tab</Btn>
          </div>
        </details>
      )}
    </div>
  );
}

/** The buttons, always in sight below the form or the plan. */
function Dock(props: { tab: ChangeTab }) {
  const { tab } = props;
  const { plan, outcome } = tab;
  const wait = shownWait({ profile: tab.profile, db: tab.db, key: tab.table });
  const reviewed = isReviewed(tab);
  const canEdit = !needsNoInput(tab.draft.kind);
  const confirmStyle = tab.draft.kind.startsWith("drop-") ? "danger" : "primary";
  return (
    <div class="dock">
      {!tab.options && !tab.busy && <Btn onClick={() => void loadOptions(tab)}>Retry</Btn>}
      {!reviewed && (
        <button type="submit" class="btn primary" disabled={tab.busy || !tab.options}>
          Review the change
        </button>
      )}
      {reviewed && plan && (
        <>
          {!outcome && (
            <Btn
              cls={`change-confirm ${confirmStyle}`}
              disabled={tab.busy || !plan.canRun}
              title={plan.canRun ? undefined : plan.noRun}
              onClick={() => void runPlan(tab)}
            >
              {changeOperation(tab)}
            </Btn>
          )}
          <Btn onClick={() => void copyScript(plan.script)}>Copy script</Btn>
          <Btn onClick={() => openInQuery(tab, plan.script)}>Open in a query tab</Btn>
          {(outcome?.replan || (!canEdit && outcome)) && (
            <Btn disabled={tab.busy} onClick={() => void review(tab)}>
              Plan again
            </Btn>
          )}
          {canEdit && (
            <Btn disabled={tab.busy} onClick={() => editAgain(tab)}>
              {outcome ? "Make another change" : "Change the inputs"}
            </Btn>
          )}
        </>
      )}
      {wait && <WaitView wait={wait} />}
    </div>
  );
}

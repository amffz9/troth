// The structure of one object on a single page (design §7), with no clicks
// needed. A foreign key is told at the column it begins with.
import { useRef } from "preact/hooks";
import { noChange, tableChangeActions } from "./changemenu";
import { EndView, KeyFacts } from "./edgeview";
import { Icon, type IconName } from "./icons";
import { type Menu, openMenuUnder } from "./menu";
import { Note, Row, Rows, Section } from "./page";
import { checkMenu, columnMenu, edgeMenu, indexMenu, triggerMenu } from "./partmenus";
import { placeName } from "./places";
import { state } from "./store";
import { hhmm, joinNames, qualifiedName, quoteName, vis } from "./text";
import type { Column, Edge, Index, IndexPart, ObjectDetail, ObjectView } from "./types";
import { Def, T } from "./ui";

export function Structure(props: { view: ObjectView }) {
  const { view } = props;
  const detail = view.detail!;
  const columns = detail.columns ?? [];
  // A key can have been read at another moment than the columns, and begin with one that is not among them.
  const atNoColumn = (view.foreignKeys ?? []).filter(
    (edge) => !columns.some((column) => column.name === edge.from.columns?.[0]),
  );
  const canBePointedTo = view.key.class === "table" || (view.referencedBy?.length ?? 0) > 0;
  return (
    <div class="page structure">
      {view.key.class === "table" && <ChangeActions view={view} />}
      <NotShown lines={detail.notShown ?? []} />
      <Properties detail={detail} />
      <StandsFor detail={detail} />
      <Parameters detail={detail} />
      <Columns columns={columns} view={view} />
      <OtherKeys edges={atNoColumn} view={view} />
      {canBePointedTo && <ReferencedBy view={view} />}
      <Indexes view={view} />
      <Checks view={view} />
      <Triggers view={view} />
      <WhatItHasNot view={view} detail={detail} />
    </div>
  );
}

/** Keep the most common structure action in sight. The menus share the context menu's actions. */
function ChangeActions(props: { view: ObjectView }) {
  const { view } = props;
  const { schema, name } = view.detail!.object;
  const { addColumn, add, rename, drop } = tableChangeActions(view.profile, { key: view.key, schema, name });
  const off = noChange(view.profile, view.key.db);
  const title = qualifiedName(schema, name);
  const head = { title, place: placeName({ profile: view.profile, db: view.key.db, key: view.key }) };
  return (
    <div class="change-actions">
      <div class="actions" role="group" aria-label="Change structure">
        <button
          type="button"
          class="btn primary"
          aria-label={`${addColumn.label} ${vis(title)}`}
          disabled={!!off}
          title={off}
          onClick={addColumn.run}
        >
          <Icon name="plus" /> {addColumn.label}
        </button>
        <ChangeMenuButton label="Add" icon="down" menu={{ head, groups: [add] }} off={off} />
        <ChangeMenuButton
          label="Table actions"
          icon="more"
          menu={{ head, groups: [[rename], [drop]] }}
          off={off}
        />
      </div>
      {off && (
        <p class="field-hint">
          <T text={off} />
        </p>
      )}
    </div>
  );
}

function ChangeMenuButton(props: { label: string; icon: IconName; menu: Menu; off?: string }) {
  const button = useRef<HTMLButtonElement>(null);
  const open = (trigger: HTMLButtonElement) => {
    trigger.focus();
    openMenuUnder(trigger, props.menu);
  };
  return (
    <button
      ref={button}
      type="button"
      class="btn"
      title={props.off}
      disabled={!!props.off}
      aria-haspopup="menu"
      aria-expanded={state.menu?.from === button.current}
      onClick={(event) => open(event.currentTarget)}
      onKeyDown={(event) => {
        if (event.key !== "ArrowDown") return;
        event.preventDefault();
        open(event.currentTarget);
      }}
    >
      {props.label} <Icon name={props.icon} />
    </button>
  );
}

/**
 * Features the read found but this version cannot show in the sections below.
 * They come first, so a reader never takes the sections for the whole object
 * (model.ObjectDetail.NotShown). The status mark is the core's and stays as is.
 */
function NotShown(props: { lines: string[] }) {
  if (!props.lines.length) return null;
  return (
    <Section title="Not shown" count={props.lines.length} cls="not-shown">
      <ul>
        {props.lines.map((line) => (
          <li key={line}>
            <T text={line} />
          </li>
        ))}
      </ul>
      <p>Troth found these but cannot show them yet. Generated DDL says that it is incomplete.</p>
    </Section>
  );
}

/** Settings of objects without columns, such as a sequence, in the engine's words. */
function Properties(props: { detail: ObjectDetail }) {
  const properties = props.detail.properties ?? [];
  if (!properties.length) return null;
  return (
    <Section title="Properties" count={properties.length}>
      <Rows>
        {properties.map((property) => (
          <Row key={property.name}>
            <td>
              <T text={property.name} />
            </td>
            <td class="code" colSpan={2}>
              <T text={property.value} />
            </td>
          </Row>
        ))}
      </Rows>
    </Section>
  );
}

function StandsFor(props: { detail: ObjectDetail }) {
  if (!props.detail.synonymFor) return null;
  return (
    <Section title="Stands for">
      <Rows>
        <Row>
          <td class="code" colSpan={3}>
            <T text={props.detail.synonymFor} />
          </td>
        </Row>
      </Rows>
    </Section>
  );
}

function Parameters(props: { detail: ObjectDetail }) {
  const parameters = props.detail.parameters ?? [];
  if (!parameters.length) return null;
  // The server lists what a function returns as its parameter 0.
  const taken = parameters.filter((parameter) => parameter.ordinal !== 0);
  return (
    <Section title="Parameters" count={taken.length}>
      <Rows>
        {parameters.map((parameter) => (
          <Row key={parameter.ordinal}>
            <td class={parameter.ordinal === 0 ? "quiet" : "code"}>
              {parameter.ordinal === 0 ? "returns" : <T text={parameter.name} />}
            </td>
            <td class="code quiet">
              <T text={parameter.type} />
            </td>
            <td class="quiet">{parameter.output && parameter.ordinal !== 0 && "output"}</td>
          </Row>
        ))}
      </Rows>
    </Section>
  );
}

function Columns(props: { columns: Column[]; view: ObjectView }) {
  const { columns, view } = props;
  if (!columns.length) return null;
  const collations = new Set(columns.map((column) => column.collation).filter((name) => !!name));
  const [collation] = collations;
  return (
    <Section title="Columns" count={columns.length}>
      <Rows>
        {columns.map((column) => (
          // One collation for all columns is said once, below them.
          <ColumnRow key={column.ordinal} column={column} view={view} showCollation={collations.size > 1} />
        ))}
      </Rows>
      <Note>
        {columns.some((column) => !column.nullable) && "Columns are not null unless marked. "}
        {collations.size === 1 && (
          <>
            Text uses <T text={collation} />.
          </>
        )}
      </Note>
    </Section>
  );
}

function ColumnRow(props: { column: Column; view: ObjectView; showCollation: boolean }) {
  const { column, view } = props;
  const foreignKeys = (view.foreignKeys ?? []).filter((edge) => edge.from.columns?.includes(column.name));
  const sign = isInPrimaryKey(column, view.detail!) ? "PK" : foreignKeys.length > 0 ? "FK" : "";
  return (
    <Row sign={sign} menu={() => columnMenu(view, column)}>
      <td class="code">
        <T text={column.name} />
      </td>
      <td class="code">
        <T text={column.type} cls="quiet" />
        {column.nullable && <span class="t-info"> null</span>}
      </td>
      <td class="code parts">
        {column.identity && (
          <span>
            <span class="quiet">identity</span>{" "}
            {column.identity.numbering ? (
              <T text={column.identity.numbering} cls="quiet" />
            ) : (
              <>
                <T text={column.identity.seed} />, <T text={column.identity.increment} />
              </>
            )}
            {column.identity.always && <span class="quiet">, always</span>}
          </span>
        )}
        {column.computed.state !== "absent" && (
          <span>
            <span class="quiet">computed{column.persisted ? ", persisted" : ""}</span>{" "}
            <Def definition={column.computed} />
          </span>
        )}
        {column.default.state !== "absent" && (
          <span>
            <span class="quiet">default</span> <Def definition={column.default} />
          </span>
        )}
        {props.showCollation && <T text={column.collation} cls="quiet" />}
        {foreignKeys.map((edge) => (
          <KeyOfColumn key={edge.key.id} edge={edge} column={column} view={view} />
        ))}
      </td>
    </Row>
  );
}

function isInPrimaryKey(column: Column, detail: ObjectDetail): boolean {
  const primary = detail.indexes?.find((index) => index.primaryKey);
  const isColumn = (part: IndexPart) => part.kind === "column" && !part.included && part.text === column.name;
  return !!primary?.parts?.some(isColumn);
}

/** Where a column's foreign key leads. A key of several columns is told at its first one. */
function KeyOfColumn(props: { edge: Edge; column: Column; view: ObjectView }) {
  const { edge, column } = props;
  const first = edge.from.columns![0];
  if (first === column.name) return <Outgoing edge={edge} view={props.view} />;
  return (
    <span class="quiet">
      with <T text={quoteName(first)} /> in <T text={edge.name} />
    </span>
  );
}

function Outgoing(props: { edge: Edge; view: ObjectView }) {
  const { edge, view } = props;
  return (
    <span>
      <Icon name="to" /> <EndView end={edge.to} profile={view.profile} />{" "}
      <KeyFacts edge={edge} end={edge.to} />
    </span>
  );
}

/** Foreign keys that begin with a column which the last read of this table did not have. */
function OtherKeys(props: { edges: Edge[]; view: ObjectView }) {
  if (!props.edges.length) return null;
  return (
    <Section title="Other keys" count={props.edges.length}>
      <Rows>
        {props.edges.map((edge) => (
          <Row key={edge.key.id} sign="FK" menu={() => edgeMenu(props.view, edge, "to")}>
            <td class="code" colSpan={3}>
              (<T text={joinNames(edge.from.columns)} />) <Outgoing edge={edge} view={props.view} />
            </td>
          </Row>
        ))}
      </Rows>
      <Note>They were read with the names. Their columns were not there when this object was read.</Note>
    </Section>
  );
}

/** Foreign keys of other tables that point here. The count wording is the core's (design §4.2). */
function ReferencedBy(props: { view: ObjectView }) {
  const { view } = props;
  const references = view.referencedBy ?? [];
  return (
    <Section title="Referenced by" count={vis(view.referencedByWording)}>
      {references.length > 0 && (
        <Rows>
          {references.map((edge) => (
            <Row key={edge.key.id} sign={<Icon name="from" />} menu={() => edgeMenu(view, edge, "from")}>
              <td class="code" colSpan={3}>
                <EndView end={edge.from} profile={view.profile} /> <span class="quiet">to</span>{" "}
                <T text={joinNames(edge.to.columns)} /> <KeyFacts edge={edge} end={edge.from} />
              </td>
            </Row>
          ))}
        </Rows>
      )}
      <Note>
        {references.length === 0 && "No table that is known here points to it. "}
        {view.edgesReadAt && `Foreign keys were read at ${hhmm(view.edgesReadAt)}, with the names.`}
      </Note>
    </Section>
  );
}

function Indexes(props: { view: ObjectView }) {
  const { view } = props;
  const indexes = view.detail?.indexes ?? [];
  if (!indexes.length) return null;
  return (
    <Section title="Indexes" count={indexes.length}>
      <Rows>
        {indexes.map((index) => (
          <IndexRow key={index.key.id} index={index} view={view} />
        ))}
      </Rows>
    </Section>
  );
}

function IndexRow(props: { index: Index; view: ObjectView }) {
  const { index, view } = props;
  const parts = partsText(index);
  const type = index.type.toLowerCase();
  const words = [
    type === "nonclustered" ? "" : type,
    index.uniqueConstraint ? "unique constraint" : index.unique && !index.primaryKey ? "unique" : "",
  ].filter(Boolean);
  const hidesPart = index.parts?.some((part) => part.kind === "not-accessible");
  return (
    <Row sign={index.primaryKey ? "PK" : index.unique ? "UQ" : ""} menu={() => indexMenu(view, index)}>
      <td class="code">
        <T text={index.name} />
      </td>
      <td class="code" colSpan={2}>
        (<T text={parts.key} />) <T text={words.join(", ")} cls="quiet" />
        {parts.included && (
          <>
            {" "}
            <span class="quiet">include</span> (<T text={parts.included} />)
          </>
        )}
        {index.filter.state !== "absent" && (
          <>
            {" "}
            <span class="quiet">where</span> <Def definition={index.filter} />
          </>
        )}
        {index.disabled && <b class="t-warn"> disabled</b>}
        {hidesPart && <b class="t-warn"> a part is hidden from this login</b>}
      </td>
    </Row>
  );
}

/** Index key and included columns as text. A part this login cannot see is said so. */
function partsText(index: Index): { key: string; included: string } {
  const key: string[] = [];
  const included: string[] = [];
  for (const part of index.parts ?? []) {
    const name = part.kind === "column" ? quoteName(part.text) : part.text;
    const prefix = part.prefixLength ? `(${part.prefixLength})` : "";
    const collation = part.collation ? ` COLLATE ${part.collation}` : "";
    const text =
      part.kind === "not-accessible"
        ? "hidden"
        : name + prefix + collation + (part.descending ? " DESC" : "");
    (part.included ? included : key).push(text);
  }
  return { key: key.join(", "), included: included.join(", ") };
}

function Checks(props: { view: ObjectView }) {
  const { view } = props;
  const checks = view.detail?.checks ?? [];
  if (!checks.length) return null;
  return (
    <Section title="Checks" count={checks.length}>
      <Rows>
        {checks.map((check) => (
          <Row key={check.key.id} menu={() => checkMenu(view, check)}>
            <td class="code">
              <T text={check.name} />
            </td>
            <td class="code" colSpan={2}>
              <Def definition={check.definition} />
              {check.disabled && <b class="t-warn"> disabled</b>}
            </td>
          </Row>
        ))}
      </Rows>
    </Section>
  );
}

function Triggers(props: { view: ObjectView }) {
  const { view } = props;
  const triggers = view.detail?.triggers ?? [];
  if (!triggers.length) return null;
  return (
    <Section title="Triggers" count={triggers.length}>
      <Rows>
        {triggers.map((trigger) => (
          <Row key={trigger.key.id} menu={() => triggerMenu(view, trigger)}>
            <td class="code">
              <T text={trigger.name} />
            </td>
            <td colSpan={2}>
              <T text={`${trigger.timing} ${(trigger.events ?? []).join(", ")}`.toLowerCase()} />
              {trigger.disabled && <b class="t-warn"> disabled</b>}
            </td>
          </Row>
        ))}
      </Rows>
    </Section>
  );
}

/** One line for the sections that are not there, so that "none" is told as a fact and not left out. */
function WhatItHasNot(props: { view: ObjectView; detail: ObjectDetail }) {
  const { view, detail } = props;
  if (view.key.class !== "table") {
    const shown = [detail.columns, detail.parameters, detail.properties, detail.notShown];
    const isEmpty = !shown.some((list) => list?.length) && !detail.synonymFor;
    return isEmpty ? <p class="quiet">It has no columns and no parameters.</p> : null;
  }
  const missing = Object.entries({
    columns: detail.columns,
    "foreign keys": view.foreignKeys,
    indexes: detail.indexes,
    checks: detail.checks,
    triggers: detail.triggers,
  }).flatMap(([name, list]) => (list?.length ? [] : [name]));
  if (!missing.length) return null;
  const last = missing.pop()!;
  return <p class="quiet has-not">It has no {missing.length ? `${missing.join(", ")} or ${last}` : last}.</p>;
}

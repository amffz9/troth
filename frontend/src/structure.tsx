// The structure of one object on a single page (design §7): parameters,
// columns, indexes, checks, foreign keys in both directions and triggers, with
// no clicks needed. Each section is its own component, in page order.
import { hhmm, qualifiedName, quoteName, vis } from "./text";
import type { Column, Edge, EdgeEnd, Index, ObjectDetail, ObjectView } from "./types";
import { ColumnList, Def, Id, Qual, T } from "./ui";
import { endWord } from "./words";
import { openObject } from "./objectActions";

export function Structure(props: { view: ObjectView }) {
  const view = props.view;
  const detail = view.detail;
  if (!detail) {
    return (
      <div class="quiet pad">
        {view.unit.state === "loading" ? "Reading…" : "No detail is shown for this object."}
      </div>
    );
  }
  // Tables show every section even when empty, with a count of 0, so "none"
  // reads as a fact rather than as something not shown. Other kinds show only
  // what they have.
  const isTable = view.key.class === "table";
  return (
    <div class="structure">
      {(detail.notShown?.length ?? 0) > 0 && <NotShownBlock lines={detail.notShown ?? []} />}
      {(detail.properties?.length ?? 0) > 0 && <PropertiesSection detail={detail} />}
      {detail.synonymFor && (
        <Section title="SYNONYM FOR">
          <div class="pad">
            <Id text={detail.synonymFor} />
          </div>
        </Section>
      )}
      {(detail.parameters?.length ?? 0) > 0 && <ParametersSection detail={detail} />}
      {((detail.columns?.length ?? 0) > 0 || isTable || view.key.class === "view") && (
        <ColumnsSection view={view} detail={detail} />
      )}
      {((detail.indexes?.length ?? 0) > 0 || isTable) && <IndexesSection detail={detail} />}
      {((detail.checks?.length ?? 0) > 0 || isTable) && <ChecksSection detail={detail} />}
      {((view.foreignKeys?.length ?? 0) > 0 || isTable) && <ForeignKeysSection view={view} />}
      {((view.referencedBy?.length ?? 0) > 0 || isTable) && <ReferencedBySection view={view} />}
      {((detail.triggers?.length ?? 0) > 0 || isTable) && <TriggersSection detail={detail} />}
    </div>
  );
}

/**
 * Features the read found but this version cannot show in the sections below.
 * They come first, so a reader never takes the sections for the whole object
 * (model.ObjectDetail.NotShown). The status mark is the core's and stays as is.
 */
function NotShownBlock(props: { lines: string[] }) {
  return (
    <section class="not-shown" role="note" aria-label="Not shown in this version">
      <h3 class="small-heading">Not shown in this version</h3>
      <ul>
        {props.lines.map((line, i) => (
          <li key={i}>
            <T text={line} />
          </li>
        ))}
      </ul>
    </section>
  );
}

/** Settings of objects without columns, such as a sequence, in the engine's words. */
function PropertiesSection(props: { detail: ObjectDetail }) {
  const properties = props.detail.properties ?? [];
  return (
    <Section title="PROPERTIES" count={properties.length}>
      <table class="grid">
        <tbody>
          {properties.map((property, i) => (
            <tr key={i}>
              <td class="quiet">
                <T text={property.name} />
              </td>
              <td>
                <T text={property.value} cls="id" />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </Section>
  );
}

function ParametersSection(props: { detail: ObjectDetail }) {
  const parameters = props.detail.parameters ?? [];
  return (
    <Section title="PARAMETERS" count={parameters.length}>
      <table class="grid">
        <thead>
          <tr>
            <th class="num">#</th>
            <th>Name</th>
            <th>Type</th>
            <th>Direction</th>
          </tr>
        </thead>
        <tbody>
          {parameters.map((parameter) => (
            <tr key={parameter.ordinal}>
              <td class="num">{parameter.ordinal}</td>
              <td>
                {parameter.ordinal === 0 ? <span class="quiet">returns</span> : <Id text={parameter.name} />}
              </td>
              <td>
                <Id text={parameter.type} cls="type" />
              </td>
              <td>{parameter.ordinal === 0 ? "" : parameter.output ? "output" : "input"}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </Section>
  );
}

function ColumnsSection(props: { view: ObjectView; detail: ObjectDetail }) {
  const columns = props.detail.columns ?? [];
  return (
    <Section title="COLUMNS" count={columns.length}>
      <table class="grid cols">
        <thead>
          <tr>
            <th class="num">#</th>
            <th>Name</th>
            <th>Type</th>
            <th>Null</th>
            <th>Identity, computed, default</th>
            <th>Keys</th>
          </tr>
        </thead>
        <tbody>
          {columns.map((column) => (
            <ColumnRow key={column.ordinal} column={column} view={props.view} />
          ))}
        </tbody>
      </table>
    </Section>
  );
}

function ColumnRow(props: { column: Column; view: ObjectView }) {
  const { column, view } = props;
  return (
    <tr>
      <td class="num">{column.ordinal}</td>
      <td>
        <Id text={column.name} />
      </td>
      <td>
        <Id text={column.type} cls="type" />
        {column.collation && (
          <div class="small">
            <Id text={column.collation} cls="quiet" />
          </div>
        )}
      </td>
      <td class={column.nullable ? "quiet nowrap" : "nowrap"}>{column.nullable ? "null" : "not null"}</td>
      {/* One column for what fills the value, so the keys stay in view in a narrow tab. */}
      <td>
        {column.identity && (
          <div class="id">
            identity(
            <T text={column.identity.seed} />,<T text={column.identity.increment} />)
          </div>
        )}
        {column.computed.state !== "absent" && (
          <div>
            as <Def definition={column.computed} />
            {column.persisted && <span class="quiet"> persisted</span>}
          </div>
        )}
        {column.default.state !== "absent" && (
          <div>
            <span class="quiet">default </span>
            <Def definition={column.default} />
          </div>
        )}
      </td>
      <td class="keys">
        {keysFor(column, view).map((key, i) => (
          <span key={i} class="key">
            {key.foreignKey ? (
              <>
                FK → <EndView end={key.foreignKey.to} profile={view.profile} />
              </>
            ) : (
              <Id text={key.text} />
            )}
          </span>
        ))}
      </td>
    </tr>
  );
}

function IndexesSection(props: { detail: ObjectDetail }) {
  const indexes = props.detail.indexes ?? [];
  return (
    <Section title="INDEXES" count={indexes.length}>
      <table class="grid">
        <thead>
          <tr>
            <th>Name</th>
            <th>Kind</th>
            <th>Key</th>
            <th>Include</th>
            <th>Filter</th>
          </tr>
        </thead>
        <tbody>
          {indexes.map((index) => {
            const parts = partsText(index);
            const kind = [
              index.type.toLowerCase(),
              index.primaryKey ? "primary key" : "",
              index.uniqueConstraint ? "unique constraint" : index.unique ? "unique" : "",
              index.filter.state !== "absent" ? "filtered" : "",
              index.disabled ? "DISABLED" : "",
            ]
              .filter(Boolean)
              .join(", ");
            const hiddenPart = (index.parts ?? []).some((part) => part.kind === "not-accessible");
            return (
              <tr key={index.key.id}>
                <td>
                  <Id text={index.name} />
                </td>
                <td>
                  <T text={kind} />
                </td>
                <td>
                  (<T text={parts.key} cls="id" />)
                  {hiddenPart && <span class="st t-warn"> part not accessible</span>}
                </td>
                <td>
                  {parts.included && (
                    <>
                      (<T text={parts.included} cls="id" />)
                    </>
                  )}
                </td>
                <td>
                  {index.filter.state !== "absent" && (
                    <>
                      WHERE <Def definition={index.filter} />
                    </>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </Section>
  );
}

function ChecksSection(props: { detail: ObjectDetail }) {
  const checks = props.detail.checks ?? [];
  return (
    <Section title="CHECKS" count={checks.length}>
      {checks.length > 0 && (
        <table class="grid">
          <tbody>
            {checks.map((check) => (
              <tr key={check.key.id}>
                <td>
                  <Id text={check.name} />
                </td>
                <td>
                  <Def definition={check.definition} />
                </td>
                <td>{check.disabled ? <span class="st t-warn">DISABLED</span> : ""}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Section>
  );
}

function ForeignKeysSection(props: { view: ObjectView }) {
  const foreignKeys = props.view.foreignKeys ?? [];
  return (
    <Section title="FOREIGN KEYS" count={foreignKeys.length}>
      {foreignKeys.length > 0 && (
        <table class="grid">
          <thead>
            <tr>
              <th>Name</th>
              <th>Columns</th>
              <th>References</th>
              <th>On delete / update</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            {foreignKeys.map((edge) => (
              <tr key={edge.key.id}>
                <td>
                  <Id text={edge.name} />
                </td>
                <td>
                  <ColumnList names={edge.from.columns} />
                </td>
                <td>
                  <EndView end={edge.to} profile={props.view.profile} />
                </td>
                <EdgeRules edge={edge} />
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Section>
  );
}

/** The cells both foreign key lists share: the delete and update rules, and whether the key is enforced. */
function EdgeRules(props: { edge: Edge }) {
  const { edge } = props;
  const inWords = (rule: string) => rule.toLowerCase().replace("_", " ");
  return (
    <>
      <td class="quiet">
        <T text={inWords(edge.onDelete)} /> / <T text={inWords(edge.onUpdate)} />
      </td>
      <td>
        {edge.disabled && <span class="st t-warn">DISABLED</span>}
        {!edge.trusted && <span class="st t-warn"> NOT TRUSTED</span>}
      </td>
    </>
  );
}

/** Foreign keys of other tables that point here. The count wording is the core's (design §4.2). */
function ReferencedBySection(props: { view: ObjectView }) {
  const view = props.view;
  const references = view.referencedBy ?? [];
  return (
    <Section title="REFERENCED BY" count={vis(view.referencedByWording)}>
      {references.length > 0 && (
        <table class="grid">
          <thead>
            <tr>
              <th>From</th>
              <th>To columns</th>
              <th>Foreign key</th>
              <th>On delete / update</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            {references.map((edge) => (
              <tr key={edge.key.id}>
                <td>
                  <EndView end={edge.from} profile={view.profile} />
                </td>
                <td>
                  <ColumnList names={edge.to.columns} />
                </td>
                <td>
                  <Id text={edge.name} />
                </td>
                <EdgeRules edge={edge} />
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {view.edgesReadAt && (
        <div class="quiet pad small">foreign keys read {hhmm(view.edgesReadAt)} with the names</div>
      )}
    </Section>
  );
}

function TriggersSection(props: { detail: ObjectDetail }) {
  const triggers = props.detail.triggers ?? [];
  return (
    <Section title="TRIGGERS" count={triggers.length}>
      {triggers.length > 0 && (
        <table class="grid">
          <tbody>
            {triggers.map((trigger) => (
              <tr key={trigger.key.id}>
                <td>
                  <Id text={trigger.name} />
                </td>
                <td>
                  <T text={`${trigger.timing} ${(trigger.events ?? []).join(", ")}`} />
                </td>
                <td>
                  {trigger.disabled ? (
                    <span class="st t-warn">DISABLED</span>
                  ) : (
                    <span class="quiet">enabled</span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Section>
  );
}

function Section(props: {
  title: string;
  count?: string | number;
  children?: preact.ComponentChildren;
  empty?: string;
}) {
  return (
    <section class="osec">
      <h3 class="small-heading">
        {props.title}
        {props.count !== undefined && <span class="count"> ({props.count})</span>}
      </h3>
      {props.children ?? <div class="quiet pad">{props.empty ?? "none"}</div>}
    </section>
  );
}

/**
 * One end of a foreign key. A resolved end is a link to its table; any other
 * end says why it is not one (design §4.3), never shown as missing.
 */
function EndView(props: { end: EdgeEnd; profile: string }) {
  const end = props.end;
  if (end.state === "resolved") {
    return (
      <>
        <button
          type="button"
          class="link"
          onClick={() => void openObject(props.profile, end.key, end.schema, end.name)}
          title={`Open ${vis(qualifiedName(end.schema, end.name))}`}
        >
          <Qual schema={end.schema} name={end.name} />
          <ColumnList names={end.columns} />
        </button>
        {end.reason && (
          <span class="quiet small">
            {" "}
            <T text={end.reason} />
          </span>
        )}
      </>
    );
  }
  return (
    <span class="st t-warn end-unresolved">
      <T text={endWord[end.state]} />
      {end.state === "outside-scope" && end.name && (
        <>
          {" "}
          (<Qual schema={end.schema} name={end.name} />)
        </>
      )}
      {end.reason && (
        <>
          : <T text={end.reason} />
        </>
      )}
    </span>
  );
}

/** The key marks of a column: PK, unique constraint names, and foreign keys it starts. */
function keysFor(column: Column, view: ObjectView): Array<{ text: string; foreignKey?: Edge }> {
  const keys: Array<{ text: string; foreignKey?: Edge }> = [];
  for (const index of view.detail?.indexes ?? []) {
    if (!(index.primaryKey || index.uniqueConstraint)) continue;
    const inKey = (index.parts ?? []).some(
      (part) => part.kind === "column" && !part.included && part.text === column.name,
    );
    if (inKey) keys.push({ text: index.primaryKey ? "PK" : index.name });
  }
  for (const foreignKey of view.foreignKeys ?? []) {
    if ((foreignKey.from.columns ?? []).includes(column.name)) keys.push({ text: "FK", foreignKey });
  }
  return keys;
}

/** Index key and included columns as text. A part this login cannot see is said so. */
function partsText(index: Index): { key: string; included: string } {
  const key: string[] = [];
  const included: string[] = [];
  for (const part of index.parts ?? []) {
    const text =
      part.kind === "not-accessible"
        ? "(not accessible)"
        : (part.kind === "column" ? quoteName(part.text) : part.text) + (part.descending ? " DESC" : "");
    (part.included ? included : key).push(text);
  }
  return { key: key.join(", "), included: included.join(", ") };
}

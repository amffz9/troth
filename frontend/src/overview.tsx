// The page of a whole database: first what is true of it now, then what in it
// deserves a look, then what it contains and what was not read.
import { attention } from "./attention";
import { Band, OutdatedBand } from "./bands";
import { DifferentDatabase } from "./differentdatabase";
import { CONNECTIONS, namesId } from "./heldViews";
import { classIcon, Icon } from "./icons";
import { openVerify } from "./lookupActions";
import { loadNames } from "./nameActions";
import { databaseStep } from "./nextstep";
import { objectMenu } from "./objectmenu";
import { openObject } from "./objectActions";
import { EmptyPage, Note, Row, Rows, Section } from "./page";
import { databaseState, isTrouble, type ItemState } from "./states";
import { conn, dbView, heldNames, type OverviewTab, samePlace, tabPlace } from "./store";
import { objectsToList } from "./tableParts";
import { hhmm, qualifiedName, quoteName } from "./text";
import type { ConnectionView, DatabaseView, NamesView, UnreadKind } from "./types";
import { Btn, T } from "./ui";
import { shownWait } from "./waits";
import { WaitView } from "./waitview";
import { classGroups } from "./words";

export function OverviewPage(props: { tab: OverviewTab }) {
  const { tab } = props;
  const connection = conn(tab.profile);
  const database = dbView(tab.profile, tab.db);
  if (!connection || !database)
    return (
      <EmptyPage title="Not there any more">
        <p>Troth has no database for this page now.</p>
      </EmptyPage>
    );
  const names = heldNames(tab.profile, tab.db);
  const state = databaseState(connection, database);
  const isExplainedAbove = isTrouble(state) && !database.difference;
  return (
    <>
      <OutdatedBand view={CONNECTIONS} />
      <OutdatedBand view={namesId(tab.profile, tab.db)} />
      {state && isExplainedAbove && (
        <Band tone={state.tone} about={database.name} step={databaseStep(connection, database)}>
          <b>
            <T text={state.word} />
          </b>{" "}
          <T text={state.why} />
        </Band>
      )}
      <div class="page overview">
        {database.difference ? (
          <DifferentDatabase connection={connection} database={database} />
        ) : (
          <Fact tab={tab} database={database} state={state} isExplainedAbove={isExplainedAbove} />
        )}
        <ToLookAt tab={tab} />
        {names && <Contents names={names} connection={connection} />}
      </div>
    </>
  );
}

/** The one thing to know. isExplainedAbove: a band already gives the reason and the next step. */
function Fact(props: {
  tab: OverviewTab;
  database: DatabaseView;
  state: ItemState | undefined;
  isExplainedAbove: boolean;
}) {
  const { tab, database, state, isExplainedAbove } = props;
  const wait = shownWait(tabPlace(tab)!);
  const readAt = database.names.mark.at;
  const isRead = database.counts !== "";
  return (
    <header class="lead">
      <h2 class="fact">
        <T text={isRead ? database.counts : state ? sentence(state.word) : "Nothing is read of it yet"} />
      </h2>
      <p class="quiet">
        {isRead && readAt && `The names were read at ${hhmm(readAt)}. An object is read when you open it. `}
        <T text={isExplainedAbove ? "" : state?.why} />
      </p>
      <div class="actions">
        {wait ? (
          <WaitView wait={wait} />
        ) : (
          database.read.allow && (
            <>
              {isRead && (
                <Btn about={database.name} onClick={() => void openVerify(tab.profile, tab.db)}>
                  Verify
                </Btn>
              )}
              {!isExplainedAbove && (
                <Btn about={database.name} onClick={() => void loadNames(tab.profile, tab.db)}>
                  {isRead ? "Read the names again" : "Read the names"}
                </Btn>
              )}
            </>
          )
        )}
      </div>
    </header>
  );
}

const sentence = (word: string) => word.charAt(0).toUpperCase() + word.slice(1);

function ToLookAt(props: { tab: OverviewTab }) {
  const { profile, db } = props.tab;
  const objects = attention().notCurrent.filter(
    ({ object, place }) => object && samePlace({ ...place, key: undefined }, { profile, db }),
  );
  if (!objects.length) return null;
  return (
    <Section title="To look at" count={objects.length}>
      <Rows>
        {objects.map(({ object, state }) => {
          const { key, schema, name } = object!.object;
          return (
            <Row
              key={key.id}
              sign={<Icon name={classIcon[key.class] ?? "info"} />}
              menu={() => objectMenu(profile, object!.object)}
            >
              <td class="code">
                <button
                  type="button"
                  class="link"
                  onClick={() => void openObject(profile, key, schema, name)}
                >
                  <T text={qualifiedName(schema, name)} />
                </button>
              </td>
              <td colSpan={2}>
                <b class={`t-${state.tone}`}>
                  <T text={state.word} />
                </b>{" "}
                <T text={state.why} />
              </td>
            </Row>
          );
        })}
      </Rows>
    </Section>
  );
}

function Contents(props: { names: NamesView; connection: ConnectionView }) {
  const { names } = props;
  const objects = objectsToList(names);
  const byClass = Map.groupBy(objects, (row) => row.object.key.class);
  const used = new Set(objects.map((row) => row.object.schema));
  const unused = (names.schemas ?? []).map((schema) => schema.name).filter((name) => !used.has(name));
  const notRead = names.notRead ?? [];
  if (!objects.length && !unused.length && !notRead.length) return null;
  return (
    <Section title={names.history ? "What was read before" : "Contents"} cls="contents">
      <Rows>
        {classGroups(byClass.keys()).map(([objectClass, title]) => (
          <Row key={objectClass} sign={<Icon name={classIcon[objectClass] ?? "info"} />}>
            <td>
              <T text={title} />
            </td>
            <td class="number">{byClass.get(objectClass)!.length.toLocaleString("en")}</td>
            <td />
          </Row>
        ))}
      </Rows>
      {names.database.coverage !== "full" && <Note>This is what the login can see. There may be more.</Note>}
      {notRead.length > 0 && (
        <Note>
          Not read in this version: <T text={notRead.map(unreadText).join(", ")} />.
        </Note>
      )}
      {unused.length > 0 && (
        <Note>
          Schemas in which nothing is listed: <T text={unused.map(quoteName).join(", ")} />.
        </Note>
      )}
    </Section>
  );
}

/** A count below 0 is one the server did not give. */
const unreadText = ({ kind, count, note }: UnreadKind) =>
  (count < 0 ? kind : `${count} ${kind}`) + (note ? ` (${note})` : "");

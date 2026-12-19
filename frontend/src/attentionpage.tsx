// The page "What to look at" (attention.ts): every thing with the word for its
// state, the program's whole reason, and the next step.
import { attention, attentionCount, type Concern } from "./attention";
import { connectionMenu } from "./connectionmenu";
import { databaseMenu } from "./databasemenu";
import { objectMenu } from "./objectmenu";
import { acceptAll } from "./databaseActions";
import { dismissWarnings } from "./heldViews";
import { classIcon, Icon } from "./icons";
import { openPageOf } from "./navigation";
import { EmptyPage, Row, Section } from "./page";
import { placeName, routeOf } from "./places";
import { placeId, type State } from "./store";
import { qualifiedName, vis } from "./text";
import { Btn, Glyph, T } from "./ui";
import { shownWait } from "./waits";
import { WaitView } from "./waitview";

export function AttentionPage(props: { appState: State }) {
  const { decide, broken, notCurrent } = attention();
  const { warnings } = props.appState;
  if (!attentionCount())
    return (
      <EmptyPage title="Nothing to look at">
        <p>Every open connection answers, and every database is the one seen before.</p>
      </EmptyPage>
    );
  return (
    <div class="page attention">
      <Concerns title="Your decision" list={decide} cls="to-decide">
        <p class="quiet">Nothing is read from these until you decide.</p>
        {props.appState.contactLost === undefined && <AcceptAllOfEach list={decide} />}
      </Concerns>
      <Concerns title="Cannot be read" list={broken}>
        <p class="quiet">What was read before stays available, and says that it is old.</p>
      </Concerns>
      <Concerns title="Not current, or not complete" list={notCurrent}>
        <p class="quiet">Objects are from the databases whose names this window has shown.</p>
      </Concerns>
      {warnings.length > 0 && (
        <Section title="From Troth" count={warnings.length} cls="from-troth">
          <p class="quiet">About the program's own files.</p>
          <ul>
            {warnings.map((warning, i) => (
              <li key={i}>
                <T text={warning} />
              </li>
            ))}
          </ul>
          <Btn id="dismiss-warnings" about="warnings" onClick={dismissWarnings}>
            Dismiss
          </Btn>
        </Section>
      )}
    </div>
  );
}

function Concerns(props: {
  title: string;
  list: Concern[];
  cls?: string;
  children: preact.ComponentChildren;
}) {
  const { title, list } = props;
  if (!list.length) return null;
  return (
    <Section title={title} count={list.length} cls={props.cls}>
      {props.children}
      <table class="rows concerns">
        <colgroup>
          <col class="col-sign" />
          <col class="col-name" />
          <col />
          <col class="col-steps" />
        </colgroup>
        <tbody>
          {list.map((concern) => (
            <ConcernRow key={placeId(concern.place)} concern={concern} />
          ))}
        </tbody>
      </table>
    </Section>
  );
}

function ConcernRow(props: { concern: Concern }) {
  const { place, connection, database, object, state, steps } = props.concern;
  const { profile } = connection;
  const wait = shownWait(place);
  const name = object
    ? qualifiedName(object.object.schema, object.object.name)
    : (database?.name ?? profile.label);
  const where = object ? placeName(place) : database ? profile.label : routeOf(connection);
  const sign = object ? (
    <Icon name={classIcon[object.object.key.class] ?? "info"} />
  ) : database ? (
    <Icon name="database" />
  ) : (
    <Glyph profile={profile} />
  );
  return (
    <Row sign={sign} menu={() => menuOfConcern(props.concern)}>
      <td>
        <button
          type="button"
          class="link"
          aria-label={vis(`${name}, ${where}`)}
          onClick={() => openPageOf(place, object?.object)}
        >
          <T text={name} />
        </button>
        <div class="quiet">
          <T text={where} />
        </div>
      </td>
      <td>
        <b class={`t-${state.tone}`}>
          <T text={state.word} />
        </b>
        <div>
          <T text={state.why} />
          {database?.difference && (
            <div class="quiet">
              {(
                [
                  ["Before", database.difference.before],
                  ["Now", database.difference.now],
                ] as const
              ).map(([label, evidence]) => (
                <p key={label}>
                  {label} · <T text={evidence.serverName} /> ·{" "}
                  <T text={evidence.guid ?? "Identifier unavailable"} />{" "}
                  {evidence.note && <T text={evidence.note} />}
                </p>
              ))}
            </div>
          )}
        </div>
      </td>
      <td class="steps-cell">
        {wait ? (
          <WaitView wait={wait} />
        ) : (
          steps.map((step) => (
            <Btn key={step.label} about={placeName(place)} onClick={step.run}>
              {step.label}
            </Btn>
          ))
        )}
      </td>
    </Row>
  );
}

const menuOfConcern = ({ connection, database, object }: Concern) =>
  object
    ? objectMenu(connection.profile.id, object.object)
    : database
      ? databaseMenu(connection, database)
      : connectionMenu(connection);

/** After a server was made anew every database on it is another one, and one answer is enough. */
function AcceptAllOfEach(props: { list: Concern[] }) {
  const databases = props.list.filter((concern) => concern.database);
  const byConnection = Map.groupBy(databases, (concern) => concern.connection);
  return (
    <div class="actions">
      {[...byConnection].map(
        ([connection, concerns]) =>
          concerns.length > 1 &&
          !concerns.some((c) => c.database?.opening) && (
            <Btn
              key={connection.profile.id}
              onClick={() =>
                void acceptAll(
                  connection,
                  concerns.map((concern) => concern.database!),
                )
              }
            >
              {`Accept all ${concerns.length} on ${connection.profile.label}`}
            </Btn>
          ),
      )}
    </div>
  );
}

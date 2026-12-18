// The question before a query may run in a read-only database with a login that
// can change data there. Both answers weigh the same.
import { conn, type QueryTab } from "./store";
import { Btn, T } from "./ui";

export function AllowQuestion(props: { tab: QueryTab; onAllow: () => void; onRefuse: () => void }) {
  const { tab } = props;
  const { right } = tab.held!;
  const user = conn(tab.profile)?.profile.user || "This login";
  return (
    <div class="allow-question" role="alert">
      {right.rights?.length ? (
        <>
          <h3>
            <T text={user} /> can change data here
          </h3>
          <p>
            On this database it may: <T text={right.rights.join(", ")} />.
          </p>
        </>
      ) : (
        <h3>
          <T text={right.reason} />
        </h3>
      )}
      <p>
        Troth will still send only statements that read. But the server would accept a change, and a function
        or a trigger can make one that Troth cannot see. Rolling back is no protection either: not everything
        can be undone.
      </p>
      <p class="quiet">
        The safe way is a login that can only read. This permission holds for every query in this database,
        and ends when you disconnect.
      </p>
      <div class="actions">
        <Btn id="do-not-allow" onClick={props.onRefuse}>
          Do not allow
        </Btn>
        <Btn onClick={props.onAllow}>Allow until I disconnect</Btn>
      </div>
    </div>
  );
}

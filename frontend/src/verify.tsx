// Verify results (design §7): each check compares independent sources and
// reports agreement or the differences, never "correct".
import { Band } from "./bands";
import { openVerify } from "./lookupActions";
import { dbView, type VerifyTab } from "./store";
import { dateTime } from "./text";
import type { VerifyCheck } from "./types";
import { Btn, T } from "./ui";
import { shownWait } from "./waits";
import { WaitView } from "./waitview";
import { counted, type Tone } from "./words";

const outcomes: Record<string, { word: string; tone: Tone }> = {
  agrees: { word: "agrees", tone: "quiet" },
  differs: { word: "differs", tone: "bad" },
  "not-checked": { word: "not checked", tone: "warn" },
};

export function VerifyPage(props: { tab: VerifyTab }) {
  const { tab } = props;
  const { view } = tab;
  const database = dbView(tab.profile, tab.db);
  const wait = shownWait({ profile: tab.profile, db: tab.db });
  const checks = view?.checks ?? [];
  return (
    <>
      {tab.error && (
        <Band tone="bad">
          <T text={tab.error} />
        </Band>
      )}
      {view && database && view.database !== database.name && (
        <Band tone="warn">
          These results are for <T text={view.database} />, which is now listed as <T text={database.name} />.
        </Band>
      )}
      <div class="page verify">
        <h2 class="fact">{view ? <Result checks={checks} /> : tab.busy ? "Verifying" : "No result"}</h2>
        <p class="quiet">
          {view && `Run ${dateTime(view.at)} on a session of its own. `}
          Verify compares independent sources. It can find differences. It cannot prove that everything is
          right.
        </p>
        <div class="actions">
          {wait ? (
            <WaitView wait={wait} />
          ) : (
            <Btn
              about={database?.name}
              disabled={tab.busy}
              onClick={() => void openVerify(tab.profile, tab.db)}
            >
              {view ? "Run again" : "Try again"}
            </Btn>
          )}
        </div>
        {checks.length > 0 && (
          <table class="checks">
            <tbody>
              {checks.map((check) => (
                <Check key={check.id} check={check} />
              ))}
            </tbody>
          </table>
        )}
      </div>
    </>
  );
}

/** The result in one line. What was not checked counts too: it agrees with nothing. */
function Result(props: { checks: VerifyCheck[] }) {
  const { checks } = props;
  const count = (outcome: string) => checks.filter((check) => check.outcome === outcome).length;
  const [agree, differ, notChecked] = [count("agrees"), count("differs"), count("not-checked")];
  const rest = notChecked > 0 && `, ${notChecked} not checked`;
  if (!differ)
    return (
      <>
        {agree} of {counted(checks.length, "check")} {agree === 1 ? "agrees" : "agree"}
        {rest}
      </>
    );
  return (
    <>
      {differ} of {counted(checks.length, "check")} found <span class="t-bad">a difference</span>
      {rest}
    </>
  );
}

function Check(props: { check: VerifyCheck }) {
  const { check } = props;
  const { word, tone } = outcomes[check.outcome] ?? { word: check.outcome, tone: "warn" as const };
  return (
    <tr data-row tabIndex={-1}>
      <td class={`t-${tone}`}>
        <T text={word} />
      </td>
      <td title={check.id}>
        <T text={check.title} />
      </td>
      <td>
        {(check.findings ?? []).map((finding, i) => (
          <div key={i}>
            <T text={finding} />
          </div>
        ))}
      </td>
    </tr>
  );
}

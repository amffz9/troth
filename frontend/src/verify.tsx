// Verify results (design §7): each check compares independent sources and
// reports agreement or the differences, never "correct".
import { conn, dbView, type VerifyTab } from "./store";
import { dateTime } from "./text";
import { Banner, Chip, Env, Id, StateWord, T } from "./ui";
import { outcomeWord } from "./words";

export function VerifyPanel(props: { tab: VerifyTab }) {
  const tab = props.tab;
  const connection = conn(tab.profile);
  const database = dbView(tab.profile, tab.db);
  return (
    <div class="verify">
      <div class="ohead">
        <span class="title">Verify</span>
        {connection && <Chip profile={connection.profile} />}
        <span class="sep">›</span>
        {database && <Id text={tab.view?.database ?? database.name} />}
        {database && <Env env={database.environment} />}
        {tab.view && <span class="quiet">on a new session at {dateTime(tab.view.at)}</span>}
        {tab.busy && (
          <span class="st t-info">
            <span class="g">◌</span>verifying
          </span>
        )}
      </div>
      <p class="hint quiet small">
        Verify reports agreement or differences between independent sources. It never reports "correct".
      </p>
      <Banner error={tab.error} />
      {tab.view && database && tab.view.database !== database.name && (
        <div class="banner t-warn">
          <strong>⚠</strong>
          <span class="reason">
            These results are for <Id text={tab.view.database} />, which is now listed as{" "}
            <Id text={database.name} />.
          </span>
        </div>
      )}
      {tab.view && (
        <table class="grid">
          <thead>
            <tr>
              <th>Check</th>
              <th>Compares</th>
              <th>Outcome</th>
              <th>Findings</th>
            </tr>
          </thead>
          <tbody>
            {(tab.view.checks ?? []).map((k) => (
              <tr key={k.id}>
                <td>
                  <T text={k.id} cls="id" />
                </td>
                <td>
                  <T text={k.title} />
                </td>
                <td>
                  <StateWord word={outcomeWord[k.outcome] ?? { glyph: "?", word: k.outcome, tone: "warn" }} />
                </td>
                <td>
                  {(k.findings ?? []).map((f, i) => (
                    <div key={i}>
                      <T text={f} />
                    </div>
                  ))}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

// The details panel (Ctrl+I): evidence, coverage and what a read does not
// prove, for the selected connection, database or object (design §7).
import { OutdatedBand } from "./bands";
import { useEffect, useState } from "preact/hooks";
import { changed, state, type State } from "./store";
import { DETAILS } from "./heldViews";
import { vis } from "./text";
import { Btn, copyText, T } from "./ui";

export function DetailsPanel(props: { appState: State }) {
  const shownDetails = props.appState.details;
  const [copied, setCopied] = useState(false);
  useEffect(() => setCopied(false), [shownDetails?.view?.statement]);
  return (
    <aside class="details" aria-label="Details" tabIndex={-1} id="details">
      <div class="dhead">
        <strong>Details</strong>
        <span class="grow" />
        <Btn
          cls="small"
          about="details"
          onClick={() => {
            state.detailsOpen = false;
            changed();
          }}
        >
          Close
        </Btn>
      </div>
      {!shownDetails && <div class="quiet pad">Select something to see its details.</div>}
      <OutdatedBand view={DETAILS} />
      {shownDetails && !shownDetails.view && !props.appState.outdated.has(DETAILS) && (
        <div class="quiet pad">Reading…</div>
      )}
      {shownDetails?.view && (
        <div class="dbody">
          <h3>
            <T text={shownDetails.view.title} />
          </h3>
          <dl>
            {(shownDetails.view.fields ?? []).map((f, i) => (
              <div key={i} class="field">
                <dt>
                  <T text={f.label} />
                </dt>
                <dd>
                  <T text={f.value} cls="id" />
                </dd>
              </div>
            ))}
          </dl>
          {(shownDetails.view.limits?.length ?? 0) > 0 && (
            <>
              <h4 class="small-heading">What this does not prove</h4>
              <ul class="limits">
                {shownDetails.view.limits!.map((l, i) => (
                  <li key={i}>
                    <T text={l} />
                  </li>
                ))}
              </ul>
            </>
          )}
          {shownDetails.view.statement && (
            <>
              <h4 class="small-heading">
                Catalog statement{" "}
                <Btn
                  cls="small"
                  onClick={async () => setCopied(await copyText(vis(shownDetails.view!.statement, true)))}
                >
                  {copied ? "Copied" : "Copy"}
                </Btn>
              </h4>
              <pre class="code small" tabIndex={0}>
                <T text={shownDetails.view.statement} ml />
              </pre>
            </>
          )}
        </div>
      )}
    </aside>
  );
}

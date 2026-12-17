// The panel at the right (Ctrl+I): how Troth knows what it shows. It has the
// evidence, the coverage, what a read does not prove, and the statement that
// was sent, for what is open or selected (design §7).
import { useEffect, useState } from "preact/hooks";
import { OutdatedBand } from "./bands";
import { DETAILS } from "./heldViews";
import { activeTab, type State } from "./store";
import { WhySuggestions } from "./suggestionwhy";
import { vis } from "./text";
import type { DetailsView } from "./types";
import { Btn, copyText, IconButton, T } from "./ui";
import { toggleDetails } from "./windowactions";

export function DetailsPanel(props: { appState: State }) {
  const { details, outdated, area } = props.appState;
  const tab = activeTab();
  if (area === "content" && tab?.kind === "query") return <WhySuggestions tab={tab} />;
  return (
    <aside class="details" aria-label="How this is known" tabIndex={-1} id="details">
      <div class="details-head">
        <h2>How this is known</h2>
        <IconButton icon="close" label="Close" keys="Ctrl+I" onClick={toggleDetails} />
      </div>
      <OutdatedBand view={DETAILS} />
      {!details && <p class="details-body quiet">Select something in the explorer.</p>}
      {details && !details.view && !outdated.has(DETAILS) && <p class="details-body quiet">Reading…</p>}
      {details?.view && <Evidence view={details.view} />}
    </aside>
  );
}

function Evidence(props: { view: DetailsView }) {
  const { title, fields, limits, statement } = props.view;
  return (
    // A stop for Tab, so that the arrow keys can scroll it.
    <div class="details-body" tabIndex={0}>
      <h3>
        <T text={title} />
      </h3>
      <dl>
        {(fields ?? []).map(({ label, value }, i) => (
          <div key={i} class="field">
            <dt>
              <T text={label} />
            </dt>
            <dd>
              <T text={value} />
            </dd>
          </div>
        ))}
      </dl>
      {!!limits?.length && (
        <>
          <h3>What this does not prove</h3>
          <ul>
            {limits.map((limit, i) => (
              <li key={i}>
                <T text={limit} />
              </li>
            ))}
          </ul>
        </>
      )}
      {statement && <Statement text={statement} />}
    </div>
  );
}

function Statement(props: { text: string }) {
  const [copied, setCopied] = useState(false);
  useEffect(() => setCopied(false), [props.text]);
  return (
    <>
      <h3>
        Statement sent
        <Btn onClick={async () => setCopied(await copyText(vis(props.text, true)))}>
          {copied ? "Copied" : "Copy"}
        </Btn>
      </h3>
      <pre>
        <T text={props.text} ml />
      </pre>
    </>
  );
}

// The source view of an object: the definition as the server stores it, or
// DDL generated from the detail read, labelled incomplete where the read was
// partial and hidden where the server withholds it.
//
// The text is the one the core holds, and comes with the object's view, so it
// is marked stale, or gone, whenever the core says so.
import { useState } from "preact/hooks";
import type { ObjectTab } from "./store";
import { readSource } from "./objectActions";
import type { Standing } from "./objectview";
import { hasSpecial } from "./text";
import type { SourceView } from "./types";
import { Banner, Btn, copyText, T, UnitWord } from "./ui";

export function Source(props: { tab: ObjectTab; standing: Standing }) {
  const { tab, standing } = props;
  const source = tab.view?.source;
  return (
    <div class="source">
      <Banner error={tab.sourceError} />
      {tab.sourceBusy && <div class="quiet pad">Reading source…</div>}
      {!source && !tab.sourceBusy && (
        <div class="quiet pad">
          Not read.{" "}
          <Btn cls="small" about={`source of ${tab.title}`} onClick={() => void readSource(tab)}>
            Read
          </Btn>
        </div>
      )}
      {source && <SourceText source={source} unconfirmed={standing.unconfirmed} />}
    </div>
  );
}

/** Copy gives the exact text: it is SQL, and an escape would change what it means. */
function SourceText(props: { source: SourceView; unconfirmed: boolean }) {
  const { source, unconfirmed } = props;
  const { unit, definition } = source;
  const [copied, setCopied] = useState(false);
  const hiddenCharacters = hasSpecial(definition.text ?? "", true);
  return (
    <>
      <div class="source-head">
        <UnitWord unit={unit} unconfirmed={unconfirmed} seconds />
        <span class="quiet">
          {source.generated ? "Generated DDL, from the detail read" : "Definition as stored by the server"}
        </span>
        {definition.state === "present" && (
          <Btn
            cls="small"
            onClick={async () => {
              setCopied(await copyText(definition.text ?? ""));
            }}
          >
            {copied ? "Copied" : "Copy"}
          </Btn>
        )}
        {definition.state === "present" && hiddenCharacters && (
          <span class="quiet">
            Characters you could not see are shown as codes such as \u202E. A copy has the characters
            themselves.
          </span>
        )}
      </div>
      {/* Why an old read is unconfirmed is said above, by the object's header. */}
      <Banner
        mark={unconfirmed && unit.mark.kind === "read" ? null : unit.mark}
        error={unit.error}
        attempt={unit.attempt}
      />
      {(source.incomplete?.length ?? 0) > 0 && (
        <div class="banner t-warn" role="status">
          <strong>⚠ INCOMPLETE</strong>
          {source.incomplete!.map((r, i) => (
            <span class="reason" key={i}>
              <T text={r} />
            </span>
          ))}
        </div>
      )}
      {definition.state === "hidden" && (
        <div class="banner t-warn">
          <strong>⚠ HIDDEN</strong>
          <span class="reason">The server withholds this definition from this login.</span>
        </div>
      )}
      {definition.state === "absent" && !unit.error && <div class="quiet pad">No definition.</div>}
      {definition.state === "present" && (
        <pre class="code" tabIndex={0}>
          <T text={definition.text} ml />
        </pre>
      )}
    </>
  );
}

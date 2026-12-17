// Small building blocks. Every database value goes through T, which renders
// text nodes only and shows special characters as visible escapes.
import type { ComponentChildren } from "preact";
import { Icon, type IconName } from "./icons";
import { colourNames } from "./connectionSwatch";
import { state } from "./store";
import { joinNames, qualifiedName, segments, vis } from "./text";
import type { Definition, Environment, Mark, Profile, Unit } from "./types";
import {
  environmentWord,
  retryText,
  unconfirmedReason,
  unitLabel,
  unverifiedTLSReason,
  unverifiedTLSWord,
  type Word,
} from "./words";

export function T(props: { text: string | null | undefined; ml?: boolean; cls?: string; tip?: boolean }) {
  const segs = segments(props.text, props.ml);
  return (
    <span class={props.cls} title={props.tip ? vis(props.text) : undefined}>
      {segs.map((g, i) =>
        g.esc ? (
          <span class="esc" key={i}>
            {g.text}
          </span>
        ) : (
          g.text
        ),
      )}
    </span>
  );
}

/** An identifier: monospace, isolated from surrounding text direction. */
export function Id(props: { text: string | null | undefined; cls?: string }) {
  return <T text={props.text} cls={"id " + (props.cls ?? "")} tip />;
}

/** "schema.name", with brackets where a name alone would be ambiguous. */
export function Qual(props: { schema?: string; name?: string }) {
  return <T text={qualifiedName(props.schema, props.name)} cls="id qual" tip />;
}

/** A list of column names in parentheses, with brackets where needed. */
export function ColumnList(props: { names: string[] | null | undefined }) {
  return (
    <>
      (<T text={joinNames(props.names)} cls="id" />)
    </>
  );
}

export function StateWord(props: { word: Word; cls?: string; tip?: string }) {
  const { word } = props;
  if (!word.word) return null;
  return (
    <span class={`st t-${word.tone} ${props.cls ?? ""}`} title={props.tip ? vis(props.tip) : undefined}>
      {word.glyph && (
        <span class="g" aria-hidden="true">
          {word.glyph}
        </span>
      )}
      {vis(word.word)}
    </span>
  );
}

/**
 * The state of something the core read. unconfirmed must be true when the view
 * it came from may be out of date (isUnconfirmed in store.ts); then a current
 * "read" is not shown.
 */
export function UnitWord(props: {
  unit: Pick<Unit, "state"> & { mark?: Mark };
  unconfirmed: boolean;
  seconds?: boolean;
}) {
  const { unit, unconfirmed } = props;
  const reasons = [...(unit.mark?.reasons ?? []), unconfirmed ? unconfirmedReason : ""]
    .filter(Boolean)
    .join(" ");
  return (
    <StateWord
      word={unitLabel(unit.state, unit.mark, unconfirmed, props.seconds)}
      tip={reasons || undefined}
    />
  );
}

/** The environment. Live, and not set, which is treated as live, stand out everywhere. */
export function Env(props: { env: Environment }) {
  return (
    <span class={`env env-${props.env || "unset"}`} title={`Environment: ${environmentWord(props.env)}`}>
      {props.env || "not set"}
    </span>
  );
}

/** The colour and letters of a connection. Its name is always beside it, so this is only decoration. */
export function Glyph(props: { profile: Pick<Profile, "colour" | "glyph"> }) {
  const { colour, glyph } = props.profile;
  return (
    <span class={`chip c-${colourNames.includes(colour) ? colour : "unknown"}`} aria-hidden="true">
      <T text={glyph} />
    </span>
  );
}

/** A button that is only an icon; its label is its name and its tooltip. */
export function IconButton(props: {
  icon: IconName;
  label: string;
  onClick: (event: Event & { currentTarget: HTMLButtonElement }) => void;
  keys?: string;
  id?: string;
  cls?: string;
  pressed?: boolean;
  disabled?: boolean;
  tab?: number;
}) {
  const { label, keys } = props;
  return (
    <button
      type="button"
      id={props.id}
      class={"icon-button " + (props.cls ?? "")}
      aria-label={label}
      title={keys ? `${label} (${keys})` : label}
      aria-pressed={props.pressed}
      disabled={props.disabled}
      tabIndex={props.tab}
      onClick={props.onClick}
    >
      <Icon name={props.icon} />
    </button>
  );
}

/** The permanent badge of a connection that accepts any certificate. */
export function TLSBadge(props: { profile: Profile }) {
  if (props.profile.tlsPolicy !== "trust-unverified") return null;
  return <StateWord word={unverifiedTLSWord} cls="tls-badge" tip={unverifiedTLSReason} />;
}

/**
 * The connection's label, glyph and colour, and the badge of an unverified
 * certificate. badge={false} is for a place that shows the badge itself.
 * Colour comes from a fixed set of classes.
 */
export function Chip(props: { profile: Profile; badge?: boolean }) {
  const colourName = colourNames.includes(props.profile.colour) ? props.profile.colour : "unknown";
  return (
    <span class="chip-wrap">
      <span class={`chip c-${colourName}`} title={`colour ${vis(props.profile.colour)}`}>
        <T text={props.profile.glyph} />
      </span>
      <T text={props.profile.label} cls="label" tip />
      {props.badge !== false && <TLSBadge profile={props.profile} />}
    </span>
  );
}

export function Def(props: { definition: Definition; ml?: boolean }) {
  switch (props.definition.state) {
    case "hidden":
      return (
        <span class="st t-warn hidden-def">
          <span class="g" aria-hidden="true">
            ⚠
          </span>
          HIDDEN (no permission)
        </span>
      );
    case "present":
      return <T text={props.definition.text} cls="id def" ml={props.ml} tip />;
    default:
      return null;
  }
}

/** Says that a view could not be fetched again. Nothing while contact is lost: that has its own banner. */
export function OutdatedBanner(props: { view: string }) {
  const reason = state.contactLost === undefined ? state.outdated.get(props.view) : undefined;
  if (reason === undefined) return null;
  return (
    <div class="banner t-warn outdated" role="status">
      <strong>⚠ MAY BE OUT OF DATE</strong>
      <span class="reason">The window could not get the current state and keeps trying.</span>
      <span class="reason">
        <T text={reason} />
      </span>
    </div>
  );
}

/** What the user must know about a read: its problems, and the reasons of its mark in words. */
export function Banner(props: {
  mark?: Mark | null;
  unconfirmed?: boolean;
  error?: string;
  attempt?: number;
}) {
  const markKind = props.mark?.kind;
  const prominent = markKind === "stale" || markKind === "partial" || markKind === "inconsistent";
  // A read mark can have reasons too, such as where its limits are stated.
  const quietReasons = prominent
    ? []
    : props.unconfirmed && markKind
      ? [unconfirmedReason]
      : (props.mark?.reasons ?? []);
  return (
    <>
      {prominent && (
        <div class={`banner t-${markKind === "inconsistent" ? "bad" : "warn"}`} role="status">
          <strong>
            {markKind === "inconsistent" ? "✕ INCONSISTENT" : markKind === "stale" ? "⚠ STALE" : "⚠ PARTIAL"}
          </strong>
          {(props.mark?.reasons ?? []).map((r, i) => (
            <span class="reason" key={i}>
              <T text={r} />
            </span>
          ))}
        </div>
      )}
      {retryText(props.attempt) && (
        <div class="banner t-info" role="status">
          ◌ {retryText(props.attempt)}
        </div>
      )}
      {quietReasons.map((reason, i) => (
        <div class="quiet small pad mark-reason" key={i}>
          <T text={reason} />
        </div>
      ))}
      {props.error && (
        <div class="banner t-bad" role="alert">
          <strong>✕</strong>
          <span class="reason">
            <T text={props.error} />
          </span>
        </div>
      )}
    </>
  );
}

/**
 * A button. about names what it acts on, for buttons whose text alone ("Retry")
 * does not say: a screen reader then hears "Retry: Stock on billing-dev".
 */
export function Btn(props: {
  onClick: () => void;
  children: ComponentChildren;
  about?: string;
  kbd?: string;
  cls?: string;
  tab?: number;
  title?: string;
  disabled?: boolean;
  id?: string;
}) {
  const name =
    props.about && typeof props.children === "string" ? `${props.children}: ${vis(props.about)}` : undefined;
  return (
    <button
      type="button"
      id={props.id}
      aria-label={name}
      class={"btn " + (props.cls ?? "")}
      onClick={props.onClick}
      tabIndex={props.tab}
      title={props.title}
      disabled={props.disabled}
    >
      {props.children}
      {props.kbd && <kbd>{props.kbd}</kbd>}
    </button>
  );
}

export async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    const textarea = document.createElement("textarea");
    textarea.value = text;
    document.body.appendChild(textarea);
    textarea.select();
    const ok = document.execCommand("copy");
    textarea.remove();
    return ok;
  }
}

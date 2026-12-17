// Small building blocks. Every database value goes through T, which renders
// text nodes only and shows special characters as visible escapes.
import type { ComponentChildren } from "preact";
import { Icon, type IconName } from "./icons";
import { colourNames } from "./connectionSwatch";
import { state } from "./store";
import { segments, vis } from "./text";
import type { Definition, Environment, Profile } from "./types";
import { environmentWord, shownKeys } from "./words";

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

/** The environment. Live, and not set, which is treated as live, stand out everywhere. */
export function Env(props: {
  env: Environment;
  inFull?: boolean;
  /** Leaves "dev" out, unless the user wants it too. */
  onlyIfNotable?: boolean;
}) {
  if (props.onlyIfNotable && props.env === "dev" && !state.settings.showDev) return null;
  return (
    <span class={`env env-${props.env || "unset"}`} title={`Environment: ${environmentWord(props.env)}`}>
      {props.env || (props.inFull ? "not set: treated as live" : "not set")}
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
      title={keys ? `${label} (${shownKeys(keys)})` : label}
      aria-pressed={props.pressed}
      disabled={props.disabled}
      tabIndex={props.tab}
      onClick={props.onClick}
    >
      <Icon name={props.icon} />
    </button>
  );
}

export function Def(props: { definition: Definition; ml?: boolean }) {
  switch (props.definition.state) {
    case "hidden":
      return <b class="t-warn">hidden from this login</b>;
    case "present":
      return <T text={props.definition.text} cls="id" ml={props.ml} tip />;
    default:
      return null;
  }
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

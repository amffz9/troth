// The band above a page: there only when something is not as it should be, with
// the reason in full and the one next step.
import type { ComponentChildren } from "preact";
import { Icon, type IconName } from "./icons";
import type { Step } from "./nextstep";
import { state } from "./store";
import { Btn, T } from "./ui";
import type { Tone } from "./words";

const bandIcon: Record<Tone, IconName> = {
  ok: "info",
  warn: "warn",
  bad: "warn",
  info: "waiting",
  quiet: "info",
};

export function Band(props: {
  tone: Tone;
  children: ComponentChildren;
  /** What the step is about, for a screen reader. */
  about?: string;
  step?: Step;
  cls?: string;
}) {
  const { tone, step } = props;
  return (
    <div class={`band band-${tone} ${props.cls ?? ""}`} role={tone === "bad" ? "alert" : "status"}>
      <Icon name={bandIcon[tone]} />
      <div class="band-text">{props.children}</div>
      {step && (
        <Btn about={props.about} onClick={step.run}>
          {step.label}
        </Btn>
      )}
    </div>
  );
}

/** Says that a view could not be fetched again. Nothing while contact is lost: that is said above the window. */
export function OutdatedBand(props: { view: string }) {
  const reason = state.contactLost === undefined ? state.outdated.get(props.view) : undefined;
  if (reason === undefined) return null;
  return (
    <Band tone="warn" cls="outdated">
      <b>This may be out of date.</b> The window could not get the current state and keeps trying.{" "}
      <T text={reason} />
    </Band>
  );
}

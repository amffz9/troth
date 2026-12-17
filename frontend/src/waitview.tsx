// Draws waits (waits.ts): what is waited for, and after some seconds how long.
import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import { Icon } from "./icons";
import { T } from "./ui";
import type { Wait } from "./waits";

/** In milliseconds. A number before this would only make people nervous. */
const TELL_AFTER = 3_000;

/** In milliseconds. A quick answer shows no sign of waiting, so that nothing flickers. */
const SHOW_AFTER = 400;

/** Shows what is in it once it has lasted longer than a moment. */
export function Later(props: { children: ComponentChildren }) {
  const [isShown, setShown] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setShown(true), SHOW_AFTER);
    return () => window.clearTimeout(timer);
  }, []);
  return isShown ? <>{props.children}</> : null;
}

/** How long something takes already, once that is worth telling. */
export function Since(props: { since: number }) {
  return <Clock since={props.since} from={TELL_AFTER} />;
}

/** How long something lasts already, from its first second. */
export const Elapsed = (props: { since: number }) => <Clock since={props.since} from={0} />;

/** "0:07", counting. Only this text is drawn again every second. */
function Clock(props: { since: number; from: number }) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  const lasted = Math.max(0, now - props.since);
  if (lasted < props.from) return null;
  const seconds = Math.floor(lasted / 1000);
  const clock = `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
  return <span class="since">{clock}</span>;
}

export function WaitView(props: { wait: Wait }) {
  return (
    <span class="wait" role="status">
      <Icon name="waiting" cls="turning" />
      <T text={props.wait.what} />
      <Since since={props.wait.since} />
    </span>
  );
}

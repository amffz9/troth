// Draws waits (waits.ts): what is waited for, and after some seconds how long.
import { useEffect, useState } from "preact/hooks";
import { Icon } from "./icons";
import { T } from "./ui";
import type { Wait } from "./waits";

/** In milliseconds. A number before this would only make people nervous. */
const TELL_AFTER = 3_000;

/** "0:07", counting. Only this text is drawn again every second. */
export function Since(props: { since: number }) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  const lasted = now - props.since;
  if (lasted < TELL_AFTER) return null;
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

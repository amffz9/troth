// A row of tabs that does not fit scrolls. This tells when, so that a button
// with the whole list can stand beside it, and keeps the active one in sight.
import { type RefObject } from "preact";
import { useLayoutEffect, useState } from "preact/hooks";

/**
 * Whether something in a row is out of sight. The active one is brought into
 * sight when another becomes active or the row gets other room, and not at any
 * other time, because the user may have scrolled the row.
 */
export function useOverflow(row: RefObject<HTMLElement | null>, active: string | null): boolean {
  const [overflows, setOverflows] = useState(false);
  useLayoutEffect(() => {
    const element = row.current;
    if (!element) return;
    const measure = () => setOverflows(element.scrollWidth > element.clientWidth + 1);
    const observer = new ResizeObserver(() => {
      measure();
      showActive(element);
    });
    observer.observe(element);
    for (const child of element.children) observer.observe(child);
    showActive(element);
    measure();
    return () => observer.disconnect();
  }, [active, row.current?.childElementCount]);
  return overflows;
}

function showActive(row: HTMLElement) {
  row.querySelector("[aria-selected=true]")?.scrollIntoView({ block: "nearest", inline: "nearest" });
}

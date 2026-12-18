// Renders only the rows in view, so lists of thousands of tables stay smooth.
import type { ComponentChildren } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";

export interface VListProps {
  count: number;
  rowH: number;
  render: (i: number) => ComponentChildren;
  keyOf: (i: number) => string;
  scrollTo?: number | null;
  /** The rows a row stands under. Those scrolled out of sight stay at the top of the list. */
  above?: (i: number) => number[];
  id?: string;
  cls?: string;
  role?: "tree" | "listbox";
  label?: string;
  active?: string;
  tabIndex?: number;
  onKeyDown?: (e: KeyboardEvent) => void;
  onContextMenu?: (e: MouseEvent) => void;
  onFocus?: () => void;
}

const OVERSCAN = 12;

export function VList(props: VListProps) {
  const ref = useRef<HTMLDivElement>(null);
  const [top, setTop] = useState(0);
  const [h, setH] = useState(800);

  useLayoutEffect(() => {
    const element = ref.current!;
    const observer = new ResizeObserver(() => setH(element.clientHeight));
    observer.observe(element);
    setH(element.clientHeight);
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    const element = ref.current;
    if (!element || props.scrollTo == null || props.scrollTo < 0) return;
    const offset = props.scrollTo * props.rowH;
    const covered = (props.above?.(props.scrollTo).length ?? 0) * props.rowH;
    if (offset - covered < element.scrollTop) element.scrollTop = offset - covered;
    else if (offset + props.rowH > element.scrollTop + element.clientHeight)
      element.scrollTop = offset + props.rowH - element.clientHeight;
  }, [props.scrollTo, props.count, h, props.rowH]);

  const first = Math.max(0, Math.floor(top / props.rowH) - OVERSCAN);
  const last = Math.min(props.count, Math.ceil((top + h) / props.rowH) + OVERSCAN);
  const rows: ComponentChildren[] = [];
  for (let i = first; i < last; i++) {
    rows.push(
      <div
        class="vrow"
        key={props.keyOf(i)}
        style={{ transform: `translateY(${i * props.rowH}px)`, height: `${props.rowH}px` }}
      >
        {props.render(i)}
      </div>,
    );
  }
  const stuck =
    props.above && props.count ? stuckRows(props.above, Math.floor(top / props.rowH), props.count) : [];
  return (
    <div
      ref={ref}
      id={props.id}
      class={"vlist " + (props.cls ?? "")}
      role={props.role}
      aria-label={props.label}
      aria-activedescendant={props.active}
      tabIndex={props.tabIndex}
      onScroll={(e) => setTop((e.currentTarget as HTMLDivElement).scrollTop)}
      onKeyDown={props.onKeyDown}
      onContextMenu={props.onContextMenu}
      onFocus={props.onFocus}
    >
      {stuck.length > 0 && (
        <div class="vstuck" aria-hidden="true">
          {stuck.map((i) => (
            <div key={props.keyOf(i)} onClick={() => (ref.current!.scrollTop = i * props.rowH)}>
              {props.render(i)}
            </div>
          ))}
        </div>
      )}
      <div class="vspace" style={{ height: `${props.count * props.rowH}px` }}>
        {rows}
      </div>
    </div>
  );
}

/**
 * The rows to keep at the top: those that the first row in sight stands under.
 * Each one kept covers another row, so the first in sight is then a later one.
 */
function stuckRows(above: (i: number) => number[], first: number, count: number): number[] {
  let stuck: number[] = [];
  for (;;) {
    const inSight = Math.min(count - 1, first + stuck.length);
    const next = above(inSight).filter((i, depth) => i < first + depth);
    if (next.length <= stuck.length) return stuck;
    stuck = next;
  }
}

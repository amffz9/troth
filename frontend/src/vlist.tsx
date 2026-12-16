// Renders only the rows in view, so lists of thousands of tables stay smooth.
import type { ComponentChildren } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";

export interface VListProps {
  count: number;
  rowH: number;
  render: (i: number) => ComponentChildren;
  keyOf: (i: number) => string;
  scrollTo?: number | null;
  id?: string;
  cls?: string;
  role?: "tree" | "listbox";
  label?: string;
  active?: string;
  tabIndex?: number;
  onKeyDown?: (e: KeyboardEvent) => void;
  onFocus?: () => void;
  /** Custom properties for the list element, set through the style object (allowed by the CSP). */
  style?: Record<string, string>;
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
    if (offset < element.scrollTop) element.scrollTop = offset;
    else if (offset + props.rowH > element.scrollTop + element.clientHeight)
      element.scrollTop = offset + props.rowH - element.clientHeight;
  }, [props.scrollTo, props.count]);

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
  return (
    <div
      ref={ref}
      id={props.id}
      class={"vlist " + (props.cls ?? "")}
      role={props.role}
      aria-label={props.label}
      style={props.style}
      aria-activedescendant={props.active}
      tabIndex={props.tabIndex}
      onScroll={(e) => setTop((e.currentTarget as HTMLDivElement).scrollTop)}
      onKeyDown={props.onKeyDown}
      onFocus={props.onFocus}
    >
      <div class="vspace" style={{ height: `${props.count * props.rowH}px` }}>
        {rows}
      </div>
    </div>
  );
}

// The neighbours of a table: the tables one foreign key away in each direction,
// drawn as boxes with lines between them.
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { endText } from "./edgetext";
import { EdgeRules } from "./edgeview";
import { openObject } from "./objectActions";
import { joinNames, qualifiedName, vis } from "./text";
import type { Edge, ObjectView } from "./types";
import { T } from "./ui";

export function Neighbours(props: { view: ObjectView }) {
  const { view } = props;
  const incoming = view.referencedBy ?? [];
  const outgoing = view.foreignKeys ?? [];
  return (
    <div class="neighbours-page">
      <div class="neighbours">
        <Lines view={view} />
        <div>
          <h2>
            Referenced by<span class="count">{vis(view.referencedByWording)}</span>
          </h2>
          {incoming.map((edge) => (
            <Neighbour key={edge.key.id} edge={edge} side="in" profile={view.profile} />
          ))}
          {!incoming.length && <p class="quiet">No table that is known here.</p>}
        </div>
        <Itself view={view} />
        <div>
          <h2>
            References<span class="count">{outgoing.length}</span>
          </h2>
          {outgoing.map((edge) => (
            <Neighbour key={edge.key.id} edge={edge} side="out" profile={view.profile} />
          ))}
          {!outgoing.length && <p class="quiet">No table.</p>}
        </div>
      </div>
      <p class="note">
        One step in each direction, from foreign keys only. Open a neighbour to move the view there.
      </p>
    </div>
  );
}

/** The table that is open, in the middle. */
function Itself(props: { view: ObjectView }) {
  const { object, indexes } = props.view.detail!;
  const primary = indexes?.find((index) => index.primaryKey);
  const columns = primary?.parts?.filter((part) => !part.included).map((part) => part.text);
  return (
    <div class="middle">
      <div class="neighbour itself">
        <b>
          <T text={qualifiedName(object.schema, object.name)} />
        </b>
        <span>this table</span>
        {columns && <T text={joinNames(columns)} cls="code" />}
      </div>
    </div>
  );
}

function Neighbour(props: { edge: Edge; side: "in" | "out"; profile: string }) {
  const { edge, side } = props;
  const end = side === "in" ? edge.from : edge.to;
  const content = (
    <>
      <b>
        <T text={endText(end)} />
      </b>
      <T text={`${joinNames(edge.from.columns)} = ${joinNames(edge.to.columns) || "?"}`} cls="code" />
      <span>
        <EdgeRules edge={edge} />
      </span>
      <T text={end.reason} />
    </>
  );
  if (end.state !== "resolved")
    return (
      <div class="neighbour closed" data-side={side}>
        {content}
      </div>
    );
  return (
    <button
      type="button"
      class="neighbour"
      data-side={side}
      data-row
      onClick={() => void openObject(props.profile, end.key, end.schema, end.name, { view: "neighbours" })}
    >
      {content}
    </button>
  );
}

// ---- the lines between the boxes -------------------------------------------------

interface Line {
  from: [x: number, y: number];
  to: [x: number, y: number];
  isDashed: boolean;
}

/** Below this the boxes stand under each other, and there is nothing to draw between them. */
const SHORTEST_LINE = 12;

/** The lines are measured, because the height of a box depends on its text. */
function Lines(props: { view: ObjectView }) {
  const svg = useRef<SVGSVGElement>(null);
  const [lines, setLines] = useState<Line[]>([]);
  useLayoutEffect(() => {
    const around = svg.current!.parentElement!;
    const measure = () => setLines(linesBetween(around));
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(around);
    return () => observer.disconnect();
  }, [props.view]);
  return (
    <svg ref={svg} class="lines" aria-hidden="true">
      {lines.map((line, i) => (
        <LineView key={i} line={line} />
      ))}
    </svg>
  );
}

function linesBetween(around: HTMLElement): Line[] {
  const origin = around.getBoundingClientRect();
  const itself = around.querySelector(".itself")!.getBoundingClientRect();
  const middleOf = (box: DOMRect) => box.top + box.height / 2 - origin.top;
  return [...around.querySelectorAll<HTMLElement>("[data-side]")].flatMap((element) => {
    const box = element.getBoundingClientRect();
    const [left, right] = element.dataset.side === "in" ? [box, itself] : [itself, box];
    if (right.left - left.right < SHORTEST_LINE) return [];
    const line: Line = {
      from: [left.right - origin.left, middleOf(left)],
      to: [right.left - origin.left, middleOf(right)],
      isDashed: element.classList.contains("closed"),
    };
    return [line];
  });
}

function LineView(props: { line: Line }) {
  const [x1, y1] = props.line.from;
  const [x2, y2] = props.line.to;
  const half = (x1 + x2) / 2;
  const tip = x2 - 6;
  return (
    <>
      <path
        d={`M${x1} ${y1}C${half} ${y1} ${half} ${y2} ${tip} ${y2}`}
        stroke-dasharray={props.line.isDashed ? "3 3" : undefined}
      />
      <path class="tip" d={`M${tip} ${y2 - 4}L${x2} ${y2}L${tip} ${y2 + 4}z`} />
    </>
  );
}

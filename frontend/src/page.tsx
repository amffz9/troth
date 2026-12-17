// What pages are made of: sections with their name in the rail at the left and
// their rows beside it, and the page that has nothing to show.
import type { ComponentChildren } from "preact";
import { moveInRow } from "./rowkeys";

export function Section(props: {
  title: string;
  count?: string | number;
  cls?: string;
  children: ComponentChildren;
}) {
  return (
    <section class={"section " + (props.cls ?? "")}>
      <h2>
        {props.title}
        {props.count !== undefined && <span class="count">{props.count}</span>}
      </h2>
      <div class="section-body">{props.children}</div>
    </section>
  );
}

/** A table whose columns stand at the same place in every section of a page. */
export function Rows(props: { children: ComponentChildren }) {
  return (
    <table class="rows">
      <colgroup>
        <col class="col-sign" />
        <col class="col-name" />
        <col class="col-type" />
        <col />
      </colgroup>
      <tbody>{props.children}</tbody>
    </table>
  );
}

/** One row of a page. It can have the focus: the arrow keys move between rows, and Enter follows its link. */
export function Row(props: { sign?: ComponentChildren; children: ComponentChildren }) {
  return (
    <tr data-row tabIndex={-1}>
      <td class="sign">{props.sign}</td>
      {props.children}
    </tr>
  );
}

/** Small text under the rows of a section. */
export function Note(props: { children: ComponentChildren }) {
  return <p class="note">{props.children}</p>;
}

/** A page that has nothing to show, and says why. */
export function EmptyPage(props: { title: string; children?: ComponentChildren }) {
  return (
    <div class="empty-page">
      {props.title && <h2>{props.title}</h2>}
      {props.children}
    </div>
  );
}

/** The keys of the rows on a page. Called for keys pressed anywhere on it. */
export function handlePageKey(event: KeyboardEvent, page: HTMLElement) {
  if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
  const target = event.target as HTMLElement;
  const row = target.closest<HTMLElement>("[data-row]");
  if (target !== page && target !== row) return; // a field or a button uses its keys itself
  if (event.key === "Enter" && row?.tagName === "TR") row.querySelector<HTMLElement>(".link, .btn")?.click();
  else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
    const rows = [...page.querySelectorAll<HTMLElement>("[data-row]")];
    if (!rows.length) return; // the page scrolls
    const at = row ? rows.indexOf(row) : event.key === "ArrowDown" ? -1 : rows.length;
    rows[moveInRow(event.key, at, rows.length)!].focus();
  } else return;
  event.preventDefault();
}

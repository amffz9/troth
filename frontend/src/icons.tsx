// The window's icons: one path each, drawn in the colour of the text around
// them. An icon never stands alone: a word or an accessible name is beside it.

const paths = {
  expandGrid: "M2 6V2h4m4 0h4v4m0 4v4h-4m-4 0H2v-4",
  restoreGrid: "M6 2v4H2m12 0h-4V2m0 12v-4h4M2 10h4v4",
  filter: "M1.5 2.5h13L9.5 8v4l-3 1.5V8z",
  key: "M7.6 8.4a3.7 3.7 0 1 1 1.7 1.7L5 14.5H2v-3h2v-2h2zM11 5h.1",
  trash: "M2 4h12M6 4V2h4v2M4 4l.6 10h6.8L12 4M7 7v4M9 7v4",
  edit: "M2 14l1-4 9-9 3 3-9 9zM10 3l3 3M3 10l3 3",
  more: "M2.5 8a.5.5 0 1 0 1 0 .5.5 0 1 0-1 0M7.5 8a.5.5 0 1 0 1 0 .5.5 0 1 0-1 0M12.5 8a.5.5 0 1 0 1 0 .5.5 0 1 0-1 0",
  command: "M5 5H3a2 2 0 1 1 2-2v10a2 2 0 1 1-2-2h10a2 2 0 1 1-2 2V3a2 2 0 1 1 2 2H5",
  export: "M8 1.5v9m-3.5-3.5L8 10.5 11.5 7M2 10v4h12v-4",
  rollback: "M6 2L2 6l4 4M2 6h7a4 4 0 0 1 0 8H7",
  history: "M2.2 6a6 6 0 1 1 .4 5M1 2v4h4M8 4.5V8l2.5 1.5",
  folder: "M1 4V2h5l2 2h5v3M1 4v9h12l2-6H3l-2 6",
  error: "M8 1.5a6.5 6.5 0 1 0 0 13 6.5 6.5 0 1 0 0-13M6 6l4 4m0-4-4 4",
  database:
    "M3 3.8a5 2 0 1 0 10 0a5 2 0 1 0-10 0M3 3.8v8.4c0 1.1 2.2 2 5 2s5-.9 5-2V3.8M3 8c0 1.1 2.2 2 5 2s5-.9 5-2",
  query: "M3 2h7l3 3v9H3zM5.5 8h5M5.5 10.8h3.5",
  play: "M4.5 2.8v10.4L13 8z",
  lock: "M3.5 7.5h9V14h-9zM5.5 7.5V5a2.5 2.5 0 0 1 5 0v2.5",
  stop: "M3.5 3.5h9v9h-9z",
  schema: "M1.8 4.2v8.3h12.4V5.6H7.6L6.2 4.2z",
  table: "M2 3h12v10H2zM2 6.2h12M6.2 6.2V13",
  view: "M1.6 8S4 4 8 4s6.4 4 6.4 4S12 12 8 12 1.6 8 1.6 8zM6.3 8a1.7 1.7 0 1 0 3.4 0a1.7 1.7 0 1 0 -3.4 0",
  procedure: "M2.5 3h11v10h-11zM5 6l2 2-2 2M8.5 10.5h2.8",
  function: "M10.8 3.2C8.6 2.4 8 4 7.7 5.5L6.3 11c-.4 1.7-1.2 2.5-2.8 1.9M5.2 6.7h5",
  synonym: "M2 12.5V8.6c0-1.5 1-2.6 2.6-2.6H13M10 3l3 3-3 3",
  sequence: "M2 12.5h3.6V9h3.6V5.5h3.6V2.5",
  trigger: "M9 1.8 3.5 9H8l-1 5.2L12.5 7H8z",
  index: "M2.5 4h7M2.5 8h5M2.5 12h3M12 3.5v9M10 10.5l2 2 2-2",
  check: "M2.5 2.5h11v11h-11zM5 8l2.2 2.2L11 6",
  to: "M2 8h11M9.5 4.5 13 8l-3.5 3.5",
  from: "M14 8H3M6.5 4.5 3 8l3.5 3.5",
  warn: "M8 2.2 14.5 13.5h-13zM8 6.5v3.3M8 11.4v.5",
  info: "M2 8a6 6 0 1 0 12 0a6 6 0 1 0 -12 0M8 7.3v3.7M8 4.8v.5",
  right: "m6 4 4 4-4 4",
  down: "m4 6 4 4 4-4",
  close: "m4 4 8 8M12 4l-8 8",
  plus: "M8 3v10M3 8h10",
  search: "M2.7 7a4.3 4.3 0 1 0 8.6 0a4.3 4.3 0 1 0 -8.6 0M10.3 10.3l3.5 3.5",
  refresh: "M13.3 6.5A5.6 5.6 0 1 0 13.6 9M13.6 2.8v3.7H9.9",
  details: "M2 3h12v10H2zM10 3v10",
  explorer: "M2 3h12v10H2zM6 3v10",
  gear: "M2 4.5h6M11 4.5h3M2 11.5h3M8 11.5h6M8 4.5a1.5 1.5 0 1 0 3 0a1.5 1.5 0 1 0 -3 0M5 11.5a1.5 1.5 0 1 0 3 0a1.5 1.5 0 1 0 -3 0",
  copy: "M5.5 5.5h8v8h-8zM10.5 5.5v-3h-8v8h3",
  back: "M13 8H3M7 4 3 8l4 4",
  forward: "M3 8h10M9 4l4 4-4 4",
  waiting: "M8 2.5A5.5 5.5 0 1 1 2.5 8",
  tick: "m3.5 8.5 3 3 6-7",
  column: "M5 2.5h6v11H5zM5 6h6M5 9.5h6",
  plug: "M5.5 2v3.5M10.5 2v3.5M3.5 5.5h9V8a4.5 4.5 0 0 1-9 0zM8 12.5V15",
  menu: "M2.5 4.5h11M2.5 8h11M2.5 11.5h11",
  certificate:
    "M2 3h12v8H2zM4.5 6h7M4.5 8.3h4M9.1 10.8a1.9 1.9 0 1 0 3.8 0a1.9 1.9 0 1 0 -3.8 0M10 12.5l-.4 2.3 1.4-.8 1.4.8-.4-2.3",
} satisfies Record<string, string>;

export type IconName = keyof typeof paths;

/** The icon of each class of object (ObjectKey.class). */
export const classIcon: Record<string, IconName> = {
  table: "table",
  view: "view",
  procedure: "procedure",
  function: "function",
  synonym: "synonym",
  sequence: "sequence",
  trigger: "trigger",
  "db-trigger": "trigger",
  constraint: "check",
};

export function Icon(props: { name: IconName; cls?: string }) {
  return (
    <svg class={"icon " + (props.cls ?? "")} viewBox="0 0 16 16" aria-hidden="true">
      <path d={paths[props.name]} />
    </svg>
  );
}

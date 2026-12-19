// One row of the explorer: an icon, a name, a little muted text and, only when
// something is not as it should be, a word.
import type { ComponentChildren } from "preact";
import type { State } from "./store";
import { openMenuFor } from "./menu";
import { rowMenu } from "./explorermenu";
import { rowDomId } from "./domids";
import { explorerSelection } from "./treerows";
import { classIcon, Icon, type IconName } from "./icons";
import { connectionState, databaseState, type ItemState } from "./states";
import { argumentsOf, hasSpecial, vis } from "./text";
import { activateRow, toggle } from "./treeactions";
import {
  filterText,
  type GroupRow,
  objectRowState,
  type ObjRow,
  type Row,
  rowPlace,
  troubleIn,
} from "./treerows";
import { describeRow } from "./treetext";
import { isReadingNames, select } from "./treestate";
import { Access, Glyph, T } from "./ui";
import { shownWait } from "./waits";
import { Since } from "./waitview";

interface RowProps {
  row: Row;
  appState: State;
  isSelected: boolean;
  /** Set when this row stands for the open tab, or when that is inside this closed row. */
  opened?: "itself" | "inside";
}

/** How far a level is moved in, and where the first one starts, in pixels. */
const INDENT = 14;
const FIRST_INDENT = 6;

export function RowView(props: RowProps) {
  const { row, isSelected, opened } = props;
  const face = rowFace(row, props.appState);
  const classes = [
    "trow",
    `k-${row.kind}`,
    isSelected && "sel",
    opened === "itself" && "is-open",
    opened === "inside" && "holds-open",
    face.isOld && "old",
  ];
  const twist = row.isOpen === undefined ? undefined : row.isOpen ? "down" : "right";
  return (
    <div
      id={rowDomId(row.node)}
      role="treeitem"
      aria-level={row.depth + 1}
      aria-selected={isSelected}
      aria-expanded={row.isOpen}
      aria-current={opened === "itself" || undefined}
      class={classes.filter(Boolean).join(" ")}
      style={{ paddingLeft: `${FIRST_INDENT + row.depth * INDENT}px` }}
      title={describeRow(row)}
      onClick={() => select(row.node)}
      onDblClick={() => activateRow(row)}
      onContextMenu={(event) => {
        select(row.node);
        openMenuFor(event, rowMenu(row));
      }}
      onAuxClick={(event) => event.button === 1 && activateRow(row, { keep: true })}
    >
      <span
        class="twisty"
        onClick={(event) => {
          if (!twist) return;
          toggle(row.node);
          event.stopPropagation();
        }}
        onDblClick={(event) => event.stopPropagation()}
      >
        {twist && <Icon name={twist} />}
      </span>
      {face.icon}
      <span class="name">{face.name}</span>
      <span class="more">{face.more}</span>
      {face.end}
    </div>
  );
}

interface Face {
  icon?: ComponentChildren;
  name: ComponentChildren;
  more?: ComponentChildren;
  end?: ComponentChildren;
  /** Its name is not a current one, or nothing below it is. */
  isOld?: boolean;
}

function rowFace(row: Row, appState: State): Face {
  const name = (text: string) => <Found text={text} filter={filterText(appState)} />;
  switch (row.kind) {
    case "conn": {
      const { connection } = row;
      const { profile } = connection;
      const state = connectionState(connection);
      const different = (connection.databases ?? []).filter((database) => database.identity === "changed");
      return {
        icon: <Glyph profile={profile} />,
        name: name(profile.label),
        isOld: !!state?.old,
        end: (
          <>
            {explorerSelection(connection) && (
              <span
                class="t-accent"
                role="img"
                aria-label="Filtered databases"
                title="Showing selected databases only. Right-click the connection and choose databases."
              >
                <Icon name="filter" />
              </span>
            )}
            <Access inFull readOnly={!profile.allowChanges} tag={profile.tag} />
            {profile.tlsPolicy === "trust-unverified" && <span class="word t-bad">not verified</span>}
            <Word state={state} row={row} />
            {!row.isOpen && <ToLookAt count={different.length} tone="bad" />}
            {/* The last slot is the dot's, also when it is empty, so that all words end at one edge. */}
            <span class="slot">{!state && <span class="dot" />}</span>
          </>
        ),
      };
    }
    case "db": {
      const { connection, database } = row;
      const state = isReadingNames(connection.profile.id, database.id)
        ? readingNames
        : databaseState(connection, database);
      const quiet = appState.contactLost !== undefined && state?.word === "unconfirmed";
      const isOther = !!database.ownTag || database.readOnly === !!connection.profile.allowChanges;
      return {
        icon: <Icon name="database" />,
        name: name(database.name),
        isOld: !!state?.old,
        end: (
          <>
            {isOther && <Access readOnly={database.readOnly} tag={database.ownTag} inFull />}
            {!quiet && <Word state={state} row={row} />}
            <span class="slot" />
          </>
        ),
      };
    }
    case "schema":
    case "kind":
      return {
        icon: row.kind === "schema" ? <Icon name="schema" /> : undefined,
        name: row.kind === "schema" ? name(row.title) : row.title,
        more: row.objects.length.toLocaleString("en"),
        isOld: holdsOldNames(row),
        end: !row.isOpen && <ToLookAt count={troubleIn(row.objects)} tone="warn" />,
      };
    case "obj": {
      const state = objectRowState(row);
      const { object } = row.object;
      const quiet = appState.contactLost !== undefined && state?.word === "unconfirmed";
      return {
        icon: <Icon name={classIcon[object.key.class] ?? "info"} />,
        name: (
          <>
            {name(object.name)}
            {argumentsOf(object.key) && <T text={argumentsOf(object.key)} cls="quiet" />}
          </>
        ),
        isOld: !!state?.old || holdsOldNames(row),
        end: !quiet && <Word state={state} row={row} />,
      };
    }
    case "note":
      return { name: <T text={row.text} /> };
  }
}

/** Whether the names under a database are of an earlier time. An object of which no more is held cannot say so itself. */
const holdsOldNames = (row: GroupRow | ObjRow) =>
  row.isHistory || !!databaseState(row.connection, row.database)?.old;

const readingNames: ItemState = { word: "reading…", tone: "info", why: "Its names are being read." };

const wordIcons: Record<string, IconName> = {
  "not connected": "plug",
  "not read": "folder",
  "not known yet": "search",
  checking: "waiting",
  "connecting…": "waiting",
  "reading…": "refresh",
  "certificate refused": "certificate",
  "certificate changed": "certificate",
  "login refused": "key",
  blocked: "lock",
  stale: "history",
};

function stateIcon(state: ItemState): IconName {
  return wordIcons[state.word] ?? (state.tone === "bad" ? "error" : state.tone === "warn" ? "warn" : "info");
}

function Word(props: { state: ItemState | undefined; row: Row }) {
  const { state } = props;
  if (!state) return null;
  const wait = state.tone === "info" ? shownWait(rowPlace(props.row)) : undefined;
  return (
    <span class={`word t-${state.tone}`} title={vis(state.word)}>
      <Icon name={stateIcon(state)} />
      <span>
        {vis(state.word)} {wait && <Since since={wait.since} />}
      </span>
    </span>
  );
}

function ToLookAt(props: { count: number; tone: "warn" | "bad" }) {
  return props.count ? <span class={`word t-${props.tone}`}>{props.count} to look at</span> : null;
}

/** A name, with the part that the filter found in strong type. */
function Found(props: { text: string; filter: string }) {
  const { text, filter } = props;
  const at = filter && !hasSpecial(text) ? text.toLowerCase().indexOf(filter) : -1;
  if (at < 0) return <T text={text} />;
  return (
    <>
      {text.slice(0, at)}
      <b>{text.slice(at, at + filter.length)}</b>
      {text.slice(at + filter.length)}
    </>
  );
}

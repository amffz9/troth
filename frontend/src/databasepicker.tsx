// Choosing a database for a folder, a file or an alias: a button that says
// what is chosen, and below it, once pressed, one list to search over the
// databases of every connection. A choice is made by one click or by typing a
// few letters and pressing Enter.
import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { connect, engineOf, loadEngines, newConnection } from "./connectionActions";
import { deleteGroup, groupsOf, saveGroup } from "./databasegroups";
import { targetWords } from "./editorActions";
import { Choice, SelectField, TextField } from "./formfields";
import { Icon } from "./icons";
import { vis } from "./text";
import type { ConnectionView, DatabaseView, EditorTarget } from "./types";
import { Btn, Glyph, T } from "./ui";

/** The connection a target is of, or undefined once it is deleted. */
const connectionOf = (target: EditorTarget | undefined, conns: ConnectionView[]) =>
  conns.find((one) => one.profile.id === target?.profile);

/** A target with its connection's colour and letters. */
export function TargetName(props: { target: EditorTarget; conns: ConnectionView[] }) {
  const connection = connectionOf(props.target, props.conns);
  return (
    <span class="target-name">
      {connection && <Glyph profile={connection.profile} />}
      <T text={targetWords(props.target)} />
    </span>
  );
}

export function DatabasePicker(props: {
  id: string;
  /** What the database is for, in the words of a sentence: "reports/daily.sql". */
  about: string;
  target: EditorTarget | undefined;
  conns: ConnectionView[];
  /** Called with what was picked; the answer comes once it is in effect. */
  onChange: (target: EditorTarget) => unknown;
  /** What the button says while nothing is chosen. */
  placeholder?: string;
  /** Offers no further databases of the connection. */
  isSingle?: boolean;
  /** Beside the button, such as Clear. */
  children?: ComponentChildren;
}) {
  const [isOpen, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const { id, about, conns } = props;
  const [target, change] = useLatest(props.target, props.onChange);
  const panelId = `${id}-panel`;
  const close = () => {
    setOpen(false);
    button.current?.focus();
  };
  const pick = (picked: EditorTarget) => {
    change(picked);
    close();
  };
  return (
    <div class="picker">
      <div class="picker-line">
        <button
          ref={button}
          id={id}
          type="button"
          class="btn picker-button"
          aria-expanded={isOpen}
          aria-controls={panelId}
          aria-label={`Database for ${vis(about)}: ${target ? vis(targetWords(target)) : "none"}`}
          onClick={() => setOpen(!isOpen)}
        >
          {target ? <TargetName target={target} conns={conns} /> : (props.placeholder ?? "Choose a database")}
          <Icon name="down" />
        </button>
        {props.children}
      </div>
      {isOpen && (
        <div
          class="picker-panel"
          id={panelId}
          role="group"
          aria-label={`Database for ${vis(about)}`}
          onKeyDown={(event) => {
            if (event.key !== "Escape") return;
            event.stopPropagation();
            close();
          }}
        >
          <DatabaseList id={id} target={target} conns={conns} onPick={pick} />
          {target && !props.isSingle && (
            <FurtherDatabases id={id} target={target} conns={conns} onChange={change} />
          )}
          <div class="actions">
            <Btn about={about} onClick={close}>
              Done
            </Btn>
          </div>
        </div>
      )}
    </div>
  );
}

/**
 * The target as last picked here, shown while its change is still under way:
 * a second quick click then adds to the first instead of undoing it.
 */
function useLatest(
  given: EditorTarget | undefined,
  onChange: (target: EditorTarget) => unknown,
): [EditorTarget | undefined, (target: EditorTarget) => void] {
  const [picked, setPicked] = useState<EditorTarget | undefined>(undefined);
  const underWay = useRef(0);
  const change = async (target: EditorTarget) => {
    setPicked(target);
    underWay.current++;
    await onChange(target);
    if (--underWay.current === 0) setPicked(undefined);
  };
  return [picked ?? given, (target) => void change(target)];
}

// ---- the list -------------------------------------------------------------------

/** At most this many databases are listed at once; typing brings the others. */
const MOST_LISTED = 60;

interface Found {
  connection: ConnectionView;
  databases: DatabaseView[];
}

/** The databases whose own name, or whose connection's, has every word sought. */
function find(conns: ConnectionView[], sought: string): Found[] {
  const words = sought.toLowerCase().split(/\s+/).filter(Boolean);
  const has = (text: string) => words.every((word) => text.toLowerCase().includes(word));
  return conns
    .map((connection) => {
      const { label } = connection.profile;
      return {
        connection,
        databases: (connection.databases ?? []).filter(({ name }) => has(`${label} ${name}`)),
        isNamed: has(label),
      };
    })
    .filter(({ databases, isNamed }) => databases.length || isNamed);
}

function DatabaseList(props: {
  id: string;
  target: EditorTarget | undefined;
  conns: ConnectionView[];
  onPick: (target: EditorTarget) => void;
}) {
  const [sought, setSought] = useState("");
  const search = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  useEffect(() => search.current?.focus(), []);
  const { target } = props;
  // The connection in use comes first, then the open ones.
  const rank = ({ profile, databases }: ConnectionView) =>
    profile.id === target?.profile ? 0 : databases?.length ? 1 : 2;
  const found = find(
    [...props.conns].sort((a, b) => rank(a) - rank(b)),
    sought,
  );
  const pick = (connection: ConnectionView, database: DatabaseView) =>
    props.onPick(retarget(target, connection.profile.id, database.id));
  /** The arrow keys go through the search box and the rows. */
  const move = (event: KeyboardEvent) => {
    if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
    event.preventDefault();
    const stops = [search.current!, ...list.current!.querySelectorAll<HTMLElement>("button")];
    const at = stops.indexOf(document.activeElement as HTMLElement);
    stops[Math.max(0, Math.min(stops.length - 1, at + (event.key === "ArrowDown" ? 1 : -1)))]?.focus();
  };
  const pickFirst = (event: KeyboardEvent) => {
    if (event.key !== "Enter") return;
    event.preventDefault(); // or the same key would press the button that gets the focus back
    const first = found.find(({ databases }) => databases.length);
    if (first) pick(first.connection, first.databases[0]);
  };
  if (!props.conns.length)
    return (
      <div class="actions">
        <span class="field-hint">There is no connection yet.</span>
        <Btn onClick={newConnection}>New connection</Btn>
      </div>
    );
  let room = MOST_LISTED;
  let hidden = 0;
  return (
    <div class="picker-find" onKeyDown={move}>
      <input
        ref={search}
        id={`${props.id}-find`}
        type="text"
        class="picker-search"
        placeholder="Find a database"
        aria-label="Find a database"
        autocomplete="off"
        spellcheck={false}
        value={sought}
        onInput={(event) => setSought(event.currentTarget.value)}
        onKeyDown={pickFirst}
      />
      <div class="picker-list" ref={list}>
        {found.map(({ connection, databases }) => {
          if (room <= 0) {
            hidden += databases.length;
            return null;
          }
          const shown = databases.slice(0, room);
          hidden += databases.length - shown.length;
          room -= Math.max(1, shown.length);
          return (
            <ConnectionDatabases
              key={connection.profile.id}
              connection={connection}
              databases={shown}
              target={target}
              onPick={(database) => pick(connection, database)}
            />
          );
        })}
        {!found.length && <p class="field-hint">Nothing has this name.</p>}
      </div>
      {hidden > 0 && (
        <p class="field-hint" role="status">
          {hidden} more. Type a part of the name to find them.
        </p>
      )}
    </div>
  );
}

/** A target with another database; the further ones stay if they are of the same connection. */
const retarget = (before: EditorTarget | undefined, profile: string, database: string): EditorTarget => ({
  profile,
  database,
  also: before?.profile === profile ? (before.also ?? []).filter((id) => id !== database) : [],
});

function ConnectionDatabases(props: {
  connection: ConnectionView;
  databases: DatabaseView[];
  target: EditorTarget | undefined;
  onPick: (database: DatabaseView) => void;
}) {
  const { connection, target } = props;
  const { profile } = connection;
  const isClosed = !connection.databases?.length;
  return (
    <div class="picker-connection" role="group" aria-label={vis(profile.label)}>
      <div class="picker-connection-name">
        <Glyph profile={profile} />
        <T text={profile.label} />
        {isClosed && (
          <>
            <span class="field-hint">not open</span>
            <Btn about={profile.label} onClick={() => void connect(profile.id)}>
              Open connection
            </Btn>
          </>
        )}
      </div>
      {props.databases.map((database) => {
        const isChosen = target?.profile === profile.id && target.database === database.id;
        return (
          <button
            key={database.id}
            type="button"
            class="picker-row"
            aria-label={`${vis(database.name)}, ${vis(profile.label)}`}
            aria-current={isChosen}
            onClick={() => props.onPick(database)}
          >
            {isChosen ? <Icon name="tick" /> : <span class="picker-no-tick" />}
            <T text={database.name} />
          </button>
        );
      })}
    </div>
  );
}

// ---- further databases -------------------------------------------------------------

/** From this many databases on, the further ones can be searched and chosen together. */
const MANY_DATABASES = 8;

/**
 * The further databases of a connection whose names may be used in full, where
 * the engine lets one statement name another database. Folded away, since most
 * folders need none. With many there is a search, and buttons that tick or
 * clear all it shows; what is ticked stays ticked while it is out of sight.
 */
function FurtherDatabases(props: {
  id: string;
  target: EditorTarget;
  conns: ConnectionView[];
  onChange: (target: EditorTarget) => void;
}) {
  useEffect(() => void loadEngines(), []);
  const [sought, setSought] = useState("");
  const { target } = props;
  const connection = connectionOf(target, props.conns);
  const others = (connection?.databases ?? []).filter((database) => database.id !== target.database);
  const isPossible = engineOf(connection?.profile.engine ?? "")?.crossDatabase ?? true;
  if (!connection || !others.length || !isPossible) return null;
  // One the open connection no longer has could be neither saved nor unticked.
  const chosen = (target.also ?? []).filter((id) => others.some((database) => database.id === id));
  const change = (ids: string[]) => props.onChange({ ...target, also: ids });
  const isMany = others.length >= MANY_DATABASES;
  const shown = others.filter(({ name }) => name.toLowerCase().includes(sought.trim().toLowerCase()));
  const shownIds = new Set(shown.map((database) => database.id));
  return (
    <details class="editors-also">
      <summary>
        Also read names from other databases of <T text={connection.profile.label} />
        {chosen.length > 0 && ` (${chosen.length})`}
      </summary>
      <p class="field-hint">SQL may then name them in full, such as OtherDatabase.schema.Table.</p>
      {isMany && (
        <div class="editors-also-tools">
          <TextField
            id={`${props.id}-also-search`}
            label="Find among them"
            value={sought}
            onInput={setSought}
          />
          <Btn onClick={() => change([...new Set([...chosen, ...shownIds])])}>Tick all shown</Btn>
          <Btn onClick={() => change(chosen.filter((id) => !shownIds.has(id)))}>Clear all shown</Btn>
          <span class="field-hint" role="status">
            {chosen.length} of {others.length} ticked
            {shown.length < others.length ? `, ${shown.length} shown` : ""}
          </span>
        </div>
      )}
      <div class={isMany ? "editors-also-list many" : "editors-also-list"}>
        {shown.map(({ id, name }) => (
          <Choice
            key={id}
            type="checkbox"
            label={vis(name)}
            checked={chosen.includes(id)}
            onChange={(on) => change(on ? [...chosen, id] : chosen.filter((one) => one !== id))}
          />
        ))}
      </div>
      {others.length > 1 && (
        <SavedGroups id={props.id} target={{ ...target, also: chosen }} others={others} onChange={change} />
      )}
    </details>
  );
}

/**
 * Sets of databases kept under a name, to tick them together for another
 * folder. Choosing one replaces the ticks; it is a copy, so changing a group
 * later changes no approved folder.
 */
function SavedGroups(props: {
  id: string;
  target: EditorTarget;
  others: DatabaseView[];
  onChange: (ids: string[]) => void;
}) {
  const [name, setName] = useState("");
  const [chosen, setChosen] = useState("");
  const { profile, database } = props.target;
  const groups = groupsOf(profile);
  const ticked = props.target.also ?? [];
  const use = (wanted: string) => {
    setChosen(wanted);
    const group = groups.find((one) => one.name === wanted);
    if (group)
      props.onChange(props.others.filter((one) => group.databases.includes(one.id)).map((one) => one.id));
  };
  const save = () => {
    saveGroup({ profile, name: name.trim(), databases: [database, ...ticked] });
    setChosen(name.trim());
    setName("");
  };
  const remove = () => {
    deleteGroup(profile, chosen);
    setChosen("");
  };
  return (
    <div class="editors-also-tools editors-groups" role="group" aria-label="Saved groups">
      {groups.length > 0 && (
        <SelectField
          id={`${props.id}-group`}
          label="Saved group"
          value={groups.some((one) => one.name === chosen) ? chosen : ""}
          options={[
            { value: "", label: "Choose…" },
            ...groups.map((one) => ({ value: one.name, label: vis(one.name) })),
          ]}
          onChange={use}
        />
      )}
      {groups.some((one) => one.name === chosen) && (
        <Btn about={vis(chosen)} onClick={remove}>
          Delete group
        </Btn>
      )}
      {ticked.length > 0 && (
        <>
          <TextField
            id={`${props.id}-group-name`}
            label="Keep these as a group named"
            value={name}
            onInput={setName}
          />
          <Btn disabled={!name.trim()} onClick={save}>
            Save as group
          </Btn>
        </>
      )}
    </div>
  );
}

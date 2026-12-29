// The settings section "Editors": folders that editors asked to use, waiting
// for the user, and the approved ones with what they are bound to. What each
// state means, and every refusal, comes from the program (internal/editor/lsp).
import { useEffect, useState } from "preact/hooks";
import { connect, engineOf, loadEngines, newConnection } from "./connectionActions";
import {
  approveRequest,
  dismissRequest,
  grantsOf,
  requestsOf,
  requestWords,
  reviewRules,
  revokeGrant,
  setAlias,
  setChoices,
  setPath,
  setTarget,
  targetWords,
} from "./editorActions";
import { deleteGroup, groupsOf, saveGroup } from "./databasegroups";
import { Choice, Group, SelectField, TextField } from "./formfields";
import type { State } from "./store";
import { dateTime, hhmm, vis } from "./text";
import type {
  ConnectionView,
  DatabaseView,
  EditorGrant,
  EditorPath,
  EditorRequest,
  EditorRule,
  EditorTarget,
} from "./types";
import { Btn, T } from "./ui";

export function EditorSettings(props: { editors: State["editors"]; conns: ConnectionView[] }) {
  const { view, error } = props.editors;
  return (
    <Group title="Editors">
      <div class="editors" id="editors" tabIndex={-1}>
        {error ? (
          <p class="refusal" role="alert">
            <T text={error} />
          </p>
        ) : !view ? (
          <p class="field-hint">Asking Troth which editors asked for names…</p>
        ) : view.off ? (
          <p class="refusal" role="alert">
            <T text={view.off} />
          </p>
        ) : (
          <>
            <p class="field-hint">
              An editor with the Troth plugin gets names for a folder only once it is approved here. It never
              runs anything, and nothing it sends approves anything.
            </p>
            <h3 class="editors-head">Waiting for you</h3>
            <Requests requests={requestsOf(view)} grants={grantsOf(view)} conns={props.conns} />
            <h3 class="editors-head">Approved folders</h3>
            <Grants grants={grantsOf(view)} conns={props.conns} />
          </>
        )}
      </div>
    </Group>
  );
}

// ---- requests -----------------------------------------------------------------------

function Requests(props: { requests: EditorRequest[]; grants: EditorGrant[]; conns: ConnectionView[] }) {
  if (!props.requests.length)
    return <p class="field-hint">No editor is waiting. An editor asks with Connect Folder.</p>;
  return (
    <ul class="editors-list" aria-label="Waiting for you">
      {props.requests.map((request) => (
        <RequestItem
          key={request.id}
          request={request}
          granted={props.grants.some((grant) => grant.root === request.root)}
          conns={props.conns}
        />
      ))}
    </ul>
  );
}

function RequestItem(props: { request: EditorRequest; granted: boolean; conns: ConnectionView[] }) {
  const { request } = props;
  const [target, setTarget] = useState<EditorTarget | undefined>(undefined);
  const chosen = target ?? firstTarget(props.conns);
  const rules = request.rules?.rules ?? [];
  const consequence = !request.paths?.length
    ? "Its files then get names from the database chosen here, unless a rule says otherwise."
    : props.granted
      ? "Only what is named changes; the rest of the folder keeps its database."
      : "Approving also approves the folder, with the same database for its other files.";
  return (
    <li class="editors-item editors-request">
      <p class="editors-ask">
        <T text={requestWords(request)} />
      </p>
      <p class="field-hint">
        Asked at {hhmm(request.at)}; the request ends at {hhmm(request.expires)}. {consequence}
      </p>
      {rules.length > 0 && (
        <>
          <p class="field-hint">
            Its rule file .troth/scope.toml has these rules. Approving accepts them as reviewed.
          </p>
          <RuleList rules={rules} />
        </>
      )}
      {props.conns.length ? (
        <TargetPicker id={`request-${request.id}`} target={chosen} conns={props.conns} onChange={setTarget} />
      ) : (
        <>
          <p class="field-hint">Add a connection first: a folder is approved for one of its databases.</p>
          <div class="actions">
            <Btn onClick={newConnection}>New connection</Btn>
          </div>
        </>
      )}
      <div class="actions">
        <Btn
          cls="primary"
          about={vis(requestWords(request))}
          disabled={!chosen?.database}
          onClick={() => chosen?.database && void approveRequest(request, chosen)}
        >
          Approve
        </Btn>
        <Btn about={vis(requestWords(request))} onClick={() => void dismissRequest(request)}>
          Dismiss
        </Btn>
      </div>
    </li>
  );
}

// ---- grants -------------------------------------------------------------------------

function Grants(props: { grants: EditorGrant[]; conns: ConnectionView[] }) {
  if (!props.grants.length) return <p class="field-hint">None yet.</p>;
  return (
    <ul class="editors-list" aria-label="Approved folders">
      {props.grants.map((grant) => (
        <GrantItem key={grant.root} grant={grant} conns={props.conns} />
      ))}
    </ul>
  );
}

function GrantItem(props: { grant: EditorGrant; conns: ConnectionView[] }) {
  const { grant } = props;
  const [confirm, setConfirm] = useState(false);
  const aliases = Object.entries(grant.aliases ?? {});
  const own = ownDatabases(grant);
  const named = new Set((grant.rules.rules ?? []).flatMap((rule) => [rule.target, ...(rule.also ?? [])]));
  const unbound = [...named].filter((alias) => !grant.aliases?.[alias]).sort();
  return (
    <li class="editors-item editors-grant">
      <p class="editors-folder">
        <T text={grant.rootLabel} />
      </p>
      <p class="field-hint">
        Approved {dateTime(grant.approved)} for <T text={grant.client || "an editor without a name"} />.
      </p>
      {grant.changed && <RulesChanged grant={grant} />}
      <h4 class="editors-subhead">Folder default</h4>
      <ul class="editors-bindings" aria-label={`Default of ${vis(grant.rootLabel)}`}>
        <Binding
          id={`default-${grant.root}`}
          about={grant.rootLabel}
          target={grant.target}
          conns={props.conns}
          onChange={(target) => setTarget(grant, target)}
        />
      </ul>
      <h4 class="editors-subhead">Aliases of the rule file</h4>
      {aliases.length || unbound.length ? (
        <ul class="editors-bindings" aria-label={`Aliases of ${vis(grant.rootLabel)}`}>
          {aliases.map(([alias, target]) => (
            <Binding
              key={alias}
              id={`alias-${grant.root}-${alias}`}
              name={alias}
              about={`alias ${alias}`}
              target={target}
              conns={props.conns}
              onChange={(chosen) => setAlias(grant, alias, chosen)}
              onClear={() => void setAlias(grant, alias, null)}
            />
          ))}
          {unbound.map((alias) => (
            <li key={alias}>
              <span>
                <T text={alias} />:{" "}
                <span class="editors-missing">no database yet; files of its rules get no names</span>
              </span>
            </li>
          ))}
        </ul>
      ) : (
        <p class="field-hint">The rule file names none.</p>
      )}
      <BindForm
        id={`alias-${grant.root}`}
        label="Alias"
        hint="As a rule of .troth/scope.toml names it in target or also."
        suggestions={unbound}
        conns={props.conns}
        start={grant.target}
        action="Bind the alias"
        onBind={(alias, target) => setAlias(grant, alias, target)}
      />
      <h4 class="editors-subhead">Files and folders with a database of their own</h4>
      {own.length ? (
        <ul class="editors-bindings" aria-label={`Files and folders of ${vis(grant.rootLabel)}`}>
          {own.map(({ path, target }) => (
            <Binding
              key={`${path.folder}-${path.path}`}
              id={`${path.folder ? "folder" : "file"}-${grant.root}-${path.path}`}
              name={ownWords(path)}
              about={ownWords(path)}
              target={target}
              conns={props.conns}
              onChange={(chosen) => setPath(grant, path, chosen)}
              onClear={() => void setPath(grant, path, null)}
            />
          ))}
        </ul>
      ) : (
        <p class="field-hint">None. The nearest one wins, and wins over every rule.</p>
      )}
      <BindForm
        id={`file-${grant.root}`}
        label="File"
        hint="Its path inside the folder, such as reports/daily.sql."
        conns={props.conns}
        start={grant.target}
        action="Set the file's database"
        onBind={(file, target) => setPath(grant, { path: file, folder: false }, target)}
      />
      <Choices grant={grant} />
      <div class="actions">
        {confirm ? (
          <div class="editors-confirm" role="group" aria-label="Remove the folder">
            <p>
              Editors lose the names of <T text={grant.rootLabel} /> at once, and its aliases and files are
              forgotten. An editor can ask again.
            </p>
            <Btn cls="primary" about={grant.rootLabel} onClick={() => void revokeGrant(grant)}>
              Remove
            </Btn>
            <Btn onClick={() => setConfirm(false)}>Keep it</Btn>
          </div>
        ) : (
          <Btn about={grant.rootLabel} onClick={() => setConfirm(true)}>
            Remove…
          </Btn>
        )}
      </div>
    </li>
  );
}

/** The files and folders of a grant that have a database of their own, by path. */
const ownDatabases = (grant: EditorGrant): { path: EditorPath; target: EditorTarget }[] =>
  [
    ...Object.entries(grant.folders ?? {}).map(([path, target]) => ({
      path: { path, folder: true },
      target,
    })),
    ...Object.entries(grant.overrides ?? {}).map(([path, target]) => ({
      path: { path, folder: false },
      target,
    })),
  ].sort((a, b) => a.path.path.localeCompare(b.path.path));

/** A path as the list shows it: a folder ends in a slash. */
const ownWords = ({ path, folder }: EditorPath) =>
  path === "." ? "the whole folder" : folder ? `${path}/` : path;

/** Databases that nothing uses now but the editor's menu still offers, each to remove. */
function Choices(props: { grant: EditorGrant }) {
  const choices = props.grant.choices ?? [];
  if (!choices.length) return null;
  return (
    <>
      <h4 class="editors-subhead">Also offered in the editor's menu</h4>
      <ul class="editors-bindings" aria-label={`Offered for ${vis(props.grant.rootLabel)}`}>
        {choices.map((target) => (
          <li key={targetWords(target)}>
            <span>
              <T text={targetWords(target)} />
            </span>
            <div class="actions">
              <Btn
                about={targetWords(target)}
                onClick={() =>
                  void setChoices(
                    props.grant,
                    choices.filter((one) => one !== target),
                  )
                }
              >
                Remove
              </Btn>
            </div>
          </li>
        ))}
      </ul>
    </>
  );
}

/**
 * What a folder, an alias or a file is bound to, with Change… to choose other
 * databases in place. Nothing changes until Save.
 */
function Binding(props: {
  id: string;
  name?: string;
  about: string;
  target: EditorTarget;
  conns: ConnectionView[];
  onChange: (target: EditorTarget) => Promise<boolean>;
  onClear?: () => void;
}) {
  const [draft, setDraft] = useState<EditorTarget | undefined>(undefined);
  const save = async () => {
    if (draft && (await props.onChange(draft))) setDraft(undefined);
  };
  return (
    <li class={draft ? "editors-binding changing" : "editors-binding"}>
      <span>
        {props.name && (
          <>
            <T text={props.name} />:{" "}
          </>
        )}
        <T text={targetWords(props.target)} />
      </span>
      {draft ? (
        <div class="editors-change" role="group" aria-label={`Change: ${vis(props.about)}`}>
          <TargetPicker id={props.id} target={draft} conns={props.conns} onChange={setDraft} />
          <div class="actions">
            <Btn cls="primary" about={props.about} disabled={!draft.database} onClick={() => void save()}>
              Save
            </Btn>
            <Btn about={props.about} onClick={() => setDraft(undefined)}>
              Cancel
            </Btn>
          </div>
        </div>
      ) : (
        <div class="actions">
          <Btn about={props.about} onClick={() => setDraft(stillThere(props.target, props.conns))}>
            Change…
          </Btn>
          {props.onClear && (
            <Btn about={props.about} onClick={props.onClear}>
              Clear
            </Btn>
          )}
        </div>
      )}
    </li>
  );
}

/** The target without databases its open connection no longer has: they could not be saved, or unticked. */
function stillThere(target: EditorTarget, conns: ConnectionView[]): EditorTarget {
  const databases = conns.find((one) => one.profile.id === target.profile)?.databases ?? [];
  if (!databases.length) return target; // not open: what it has is not known
  const has = (id: string) => databases.some((database) => database.id === id);
  return {
    ...target,
    database: has(target.database) ? target.database : "",
    also: (target.also ?? []).filter(has),
  };
}

/** "Rules changed — review": what the new rule file changes, and accepting it. */
function RulesChanged(props: { grant: EditorGrant }) {
  const change = props.grant.changed!;
  const touched = [...(change.paths ?? []), ...(change.aliases ?? []).map((alias) => `alias ${alias}`)];
  return (
    <div class="editors-changed" role="group" aria-label="Rules changed">
      <p class="editors-changed-head">Rules changed — review</p>
      {change.problem ? (
        <p>
          The rule file cannot be read: <T text={change.problem} /> The folder gets no names until it is
          fixed.
        </p>
      ) : (
        <>
          <p>
            The folder gets no names until the new rules are accepted. They change:{" "}
            <T text={touched.join(", ") || "the order of the rules"} />.
          </p>
          <RuleList rules={change.rules.rules ?? []} />
          <div class="actions">
            <Btn cls="primary" about={props.grant.rootLabel} onClick={() => void reviewRules(props.grant)}>
              Accept the new rules
            </Btn>
          </div>
        </>
      )}
    </div>
  );
}

function RuleList(props: { rules: EditorRule[] }) {
  return (
    <ol class="editors-rules">
      {props.rules.map((rule) => (
        <li key={rule.line}>
          <span class="field-hint">line {rule.line}</span> <T text={rule.path} /> → <T text={rule.target} />
          {rule.also?.length ? (
            <>
              , also <T text={rule.also.join(", ")} />
            </>
          ) : null}
        </li>
      ))}
    </ol>
  );
}

// ---- choosing a database ----------------------------------------------------------

/** A name and a database for it, then a button. */
function BindForm(props: {
  id: string;
  label: string;
  hint: string;
  suggestions?: string[];
  conns: ConnectionView[];
  start: EditorTarget;
  action: string;
  onBind: (name: string, target: EditorTarget) => Promise<boolean>;
}) {
  const [name, setName] = useState("");
  const [target, setTarget] = useState<EditorTarget | undefined>(undefined);
  const chosen = target ?? props.start;
  const listId = `${props.id}-names`;
  const bind = async () => {
    if (await props.onBind(name.trim(), chosen)) setName("");
  };
  return (
    <div class="editors-bind">
      <TextField
        id={`${props.id}-name`}
        label={props.label}
        value={name}
        hint={props.hint}
        onInput={setName}
        list={props.suggestions?.length ? listId : undefined}
      />
      {props.suggestions?.length ? (
        <datalist id={listId}>
          {props.suggestions.map((suggestion) => (
            <option key={suggestion} value={suggestion} />
          ))}
        </datalist>
      ) : null}
      <TargetPicker id={props.id} target={chosen} conns={props.conns} onChange={setTarget} />
      <div class="actions">
        <Btn disabled={!name.trim()} onClick={() => void bind()}>
          {props.action}
        </Btn>
      </div>
    </div>
  );
}

/** Where a choice starts: the first open connection's first database, else the first connection, still without one. */
const firstTarget = (conns: ConnectionView[]): EditorTarget | undefined => {
  const connection = conns.find((one) => one.databases?.length) ?? conns[0];
  return (
    connection && { profile: connection.profile.id, database: connection.databases?.[0]?.id ?? "", also: [] }
  );
};

/**
 * A connection, one of its databases, and further databases of the same
 * connection whose names a folder may use in full, where the engine lets one
 * statement name another database.
 */
function TargetPicker(props: {
  id: string;
  target: EditorTarget | undefined;
  conns: ConnectionView[];
  onChange: (target: EditorTarget) => void;
}) {
  useEffect(() => void loadEngines(), []);
  const { target, conns } = props;
  const connection = conns.find((one) => one.profile.id === target?.profile);
  const databases = connection?.databases ?? [];
  const crossDatabase = engineOf(connection?.profile.engine ?? "")?.crossDatabase ?? true;
  const also = new Set(target?.also ?? []);
  const others = databases.filter((database) => database.id !== target?.database);
  const choose = (profile: string) => {
    const first = conns.find((one) => one.profile.id === profile)?.databases?.[0];
    props.onChange({ profile, database: first?.id ?? "", also: [] });
  };
  // A connection opened from here lists its databases a moment later: the first is then the choice.
  const firstDatabase = databases[0]?.id;
  useEffect(() => {
    if (target && !target.database && firstDatabase) props.onChange({ ...target, database: firstDatabase });
  }, [target?.profile, firstDatabase]);
  return (
    <div class="editors-target">
      <SelectField
        id={`${props.id}-connection`}
        label="Connection"
        value={target?.profile ?? ""}
        options={conns.map((one) => ({ value: one.profile.id, label: vis(one.profile.label) }))}
        onChange={choose}
      />
      <SelectField
        id={`${props.id}-database`}
        label="Database"
        value={target?.database ?? ""}
        options={databases.map((database) => ({ value: database.id, label: vis(database.name) }))}
        onChange={(database) =>
          target && props.onChange({ ...target, database, also: [...also].filter((id) => id !== database) })
        }
      />
      {connection && !databases.length && (
        <div class="editors-closed">
          <span class="field-hint">This connection is not open, so its databases are not listed.</span>
          <Btn onClick={() => void connect(connection.profile.id)}>Open connection</Btn>
        </div>
      )}
      {crossDatabase && others.length > 0 && target && (
        <FurtherDatabases
          id={props.id}
          others={others}
          chosen={also}
          target={target}
          onChange={(ids) => props.onChange({ ...target, also: ids })}
        />
      )}
    </div>
  );
}

/** From this many databases on, the further ones can be searched and chosen together. */
const MANY_DATABASES = 8;

/**
 * The further databases of a connection, each to tick. A connection with
 * many gets a search above them and buttons that tick or clear all that the
 * search shows; what is ticked stays ticked while it is out of sight.
 */
function FurtherDatabases(props: {
  id: string;
  others: DatabaseView[];
  chosen: Set<string>;
  target: EditorTarget;
  onChange: (ids: string[]) => void;
}) {
  const [sought, setSought] = useState("");
  const { others, chosen } = props;
  const isMany = others.length >= MANY_DATABASES;
  const shown = others.filter((database) =>
    database.name.toLowerCase().includes(sought.trim().toLowerCase()),
  );
  const shownIds = new Set(shown.map((database) => database.id));
  const tick = (id: string, on: boolean) =>
    props.onChange(on ? [...chosen, id] : [...chosen].filter((one) => one !== id));
  return (
    <div class="choices editors-also" role="group" aria-label="Further databases">
      <span class="label">Further databases its names may use, written in full</span>
      {isMany && (
        <div class="editors-also-tools">
          <TextField
            id={`${props.id}-also-search`}
            label="Find a database"
            value={sought}
            onInput={setSought}
          />
          <Btn onClick={() => props.onChange([...new Set([...chosen, ...shownIds])])}>Tick all shown</Btn>
          <Btn onClick={() => props.onChange([...chosen].filter((id) => !shownIds.has(id)))}>
            Clear all shown
          </Btn>
          <span class="field-hint" role="status">
            {chosen.size} of {others.length} ticked
            {shown.length < others.length ? `, ${shown.length} shown` : ""}
          </span>
        </div>
      )}
      <div class={isMany ? "editors-also-list many" : "editors-also-list"}>
        {shown.map((database) => (
          <Choice
            key={database.id}
            type="checkbox"
            label={vis(database.name)}
            checked={chosen.has(database.id)}
            onChange={(on) => tick(database.id, on)}
          />
        ))}
      </div>
      {others.length > 1 && (
        <SavedGroups id={props.id} target={props.target} others={others} onChange={props.onChange} />
      )}
    </div>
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
      <TextField id={`${props.id}-group-name`} label="Name for a group" value={name} onInput={setName} />
      <Btn disabled={!name.trim() || !ticked.length} onClick={save}>
        Save as group
      </Btn>
    </div>
  );
}

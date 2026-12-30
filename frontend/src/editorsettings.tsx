// The settings section "Editors": folders that editors asked to use, waiting
// for the user, and for each approved folder what gets its names from where.
// A change takes effect when it is made and can be undone from the message
// about it. What each state means, and every refusal, comes from the program
// (internal/editor/lsp).
import type { ComponentChildren } from "preact";
import { useEffect, useState } from "preact/hooks";
import { DatabasePicker, TargetName } from "./databasepicker";
import {
  approveRequest,
  dismissRequest,
  grantsOf,
  missingPaths,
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
import { Group, TextField } from "./formfields";
import { Icon, type IconName } from "./icons";
import { connectionStep } from "./nextstep";
import { connectionState, databaseState } from "./states";
import type { State } from "./store";
import { dateTime, hhmm, vis } from "./text";
import type {
  ConnectionView,
  EditorGrant,
  EditorMissing,
  EditorPath,
  EditorRequest,
  EditorRule,
  EditorTarget,
} from "./types";
import { Btn, T } from "./ui";

export function EditorSettings(props: { editors: State["editors"]; conns: ConnectionView[] }) {
  const { view, error } = props.editors;
  const problem = error ?? view?.off;
  return (
    <Group
      title="Editors"
      words="vs code vscode visual studio jetbrains phpstorm intellij rider datagrip android studio plugin extension folder project"
    >
      <div class="editors" id="editors" tabIndex={-1}>
        {problem ? (
          <p class="refusal" role="alert">
            <T text={problem} />
          </p>
        ) : !view ? (
          <p class="field-hint">Asking Troth which editors asked for names…</p>
        ) : (
          <>
            <Requests requests={requestsOf(view)} grants={grantsOf(view)} conns={props.conns} />
            <Grants grants={grantsOf(view)} conns={props.conns} />
            <p class="field-hint">
              Editors with the Troth plugin get names only for the folders above. They never run anything, and
              nothing they send approves anything.
            </p>
          </>
        )}
      </div>
    </Group>
  );
}

// ---- requests -----------------------------------------------------------------------

function Requests(props: { requests: EditorRequest[]; grants: EditorGrant[]; conns: ConnectionView[] }) {
  if (!props.requests.length)
    return (
      <p class="field-hint">
        No editor is waiting. To add a folder, open it in the editor and choose Connect Folder there.
      </p>
    );
  return (
    <>
      <h3 class="editors-head">Waiting for you</h3>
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
    </>
  );
}

/** Where a choice starts: the first open connection's first database, or none. */
const firstTarget = (conns: ConnectionView[]): EditorTarget | undefined => {
  const connection = conns.find((one) => one.databases?.length);
  return connection && { profile: connection.profile.id, database: connection.databases![0].id, also: [] };
};

function RequestItem(props: { request: EditorRequest; granted: boolean; conns: ConnectionView[] }) {
  const { request, conns } = props;
  const [target, setTarget] = useState<EditorTarget | undefined>(undefined);
  const chosen = target ?? firstTarget(conns);
  const rules = request.rules?.rules ?? [];
  const words = vis(requestWords(request));
  const consequence = !request.paths?.length
    ? "All its files then get names from this database, unless a rule says otherwise."
    : props.granted
      ? "Only what is named changes; the rest of the folder keeps its database."
      : "Approving also approves the folder, with the same database for its other files.";
  return (
    <li class="editors-card editors-request">
      <p class="editors-ask">
        <T text={requestWords(request)} />
      </p>
      <DatabasePicker
        id={`request-${request.id}`}
        about={request.rootLabel}
        target={chosen}
        conns={conns}
        onChange={setTarget}
      >
        <Btn
          cls="primary"
          about={words}
          disabled={!chosen}
          onClick={() => chosen && void approveRequest(request, chosen)}
        >
          Approve
        </Btn>
        <Btn about={words} onClick={() => void dismissRequest(request)}>
          Dismiss
        </Btn>
      </DatabasePicker>
      <p class="field-hint">
        {consequence} The request ends at {hhmm(request.expires)}.
      </p>
      {rules.length > 0 && (
        <>
          <p class="field-hint">
            Its rule file .troth/scope.toml has these rules. Approving accepts them as reviewed.
          </p>
          <RuleList rules={rules} />
        </>
      )}
    </li>
  );
}

// ---- approved folders ----------------------------------------------------------------

/** From this many approved folders on they can be searched. */
const MANY_FOLDERS = 5;

function Grants(props: { grants: EditorGrant[]; conns: ConnectionView[] }) {
  const [sought, setSought] = useState("");
  const { grants, conns } = props;
  if (!grants.length) return null;
  const shown = grants.filter((grant) => wordsOf(grant).includes(sought.trim().toLowerCase()));
  return (
    <>
      <h3 class="editors-head">Approved folders</h3>
      {grants.length >= MANY_FOLDERS && (
        <TextField
          id="editors-find"
          label="Find a folder, file or database"
          value={sought}
          onInput={setSought}
        />
      )}
      <ul class="editors-list" aria-label="Approved folders">
        {shown.map((grant) => (
          <GrantItem key={grant.root} grant={grant} conns={conns} />
        ))}
      </ul>
      {!shown.length && <p class="field-hint">No approved folder has this in it.</p>}
    </>
  );
}

/** All that an approved folder can be found by. */
function wordsOf(grant: EditorGrant): string {
  const bound = [grant.aliases, grant.folders, grant.overrides].flatMap((some) => Object.entries(some ?? {}));
  const words = [
    grant.rootLabel,
    targetWords(grant.target),
    ...bound.flatMap(([name, target]) => [name, targetWords(target)]),
  ];
  return words.join("\n").toLowerCase();
}

function GrantItem(props: { grant: EditorGrant; conns: ConnectionView[] }) {
  const { grant, conns } = props;
  return (
    <li class="editors-card editors-grant">
      <GrantHead grant={grant} conns={conns} />
      {grant.changed && <RulesChanged grant={grant} />}
      <ul class="editors-rows" aria-label={`Databases of ${vis(grant.rootLabel)}`}>
        <Row icon="folder" name="Everything in it" note="unless something below says otherwise">
          <DatabasePicker
            id={`default-${grant.root}`}
            about={grant.rootLabel}
            target={grant.target}
            conns={conns}
            onChange={(target) => setTarget(grant, target)}
          />
        </Row>
        <RuleRows grant={grant} conns={conns} />
        <OwnRows grant={grant} conns={conns} />
      </ul>
      <AddPath grant={grant} conns={conns} />
      <MenuChoices grant={grant} conns={conns} />
    </li>
  );
}

/** The folder, whether it gets names now, and removing it. */
function GrantHead(props: { grant: EditorGrant; conns: ConnectionView[] }) {
  const { grant } = props;
  const [confirm, setConfirm] = useState(false);
  return (
    <div class="editors-card-head">
      <p class="editors-folder">
        <T text={grant.rootLabel} />
      </p>
      <GrantState grant={grant} conns={props.conns} />
      {!confirm && (
        <Btn about={grant.rootLabel} onClick={() => setConfirm(true)}>
          Remove…
        </Btn>
      )}
      <p class="field-hint" title={`Approved ${dateTime(grant.approved)}`}>
        {grant.connected?.length ? (
          <>
            Open in <T text={grant.connected.join(", ")} />
          </>
        ) : (
          <>
            Asked for by <T text={grant.client || "an editor without a name"} />, not open now
          </>
        )}
      </p>
      {confirm && (
        <div class="editors-confirm" role="group" aria-label="Remove the folder">
          <p>
            Editors lose the names of <T text={grant.rootLabel} /> at once, and the databases chosen below are
            forgotten. An editor can ask again.
          </p>
          <Btn cls="primary" about={grant.rootLabel} onClick={() => void revokeGrant(grant)}>
            Remove
          </Btn>
          <Btn onClick={() => setConfirm(false)}>Keep it</Btn>
        </div>
      )}
    </div>
  );
}

/** Whether the folder gets names, in a word, with the button that puts it right. */
function GrantState(props: { grant: EditorGrant; conns: ConnectionView[] }) {
  const { grant, conns } = props;
  const connection = conns.find((one) => one.profile.id === grant.target.profile);
  if (grant.changed) return <span class="editors-state bad">No names: rules changed</span>;
  if (!connection) return <span class="editors-state bad">No names: its connection is deleted</span>;
  if (connection.transport !== "connected") {
    const step = connectionStep(connection);
    return (
      <span class="editors-state bad">
        <T text={`Approved, but ${connection.profile.label} is ${connectionState(connection)?.word}`} />
        {step && (
          <Btn about={connection.profile.label} onClick={step.run}>
            {step.label}
          </Btn>
        )}
      </span>
    );
  }
  const database = connection.databases?.find((one) => one.id === grant.target.database);
  if (!database) return <span class="editors-state bad">No names: its database is gone</span>;
  // The program gives no names of a database unless it knows that it is the same one.
  if (database.identity !== "matching" && !database.opening)
    return (
      <span class="editors-state bad">
        <T
          text={`No names: ${database.name} is ${databaseState(connection, database)?.word ?? "not checked"}`}
        />
      </span>
    );
  return (
    <span class="editors-state good">
      <Icon name="tick" /> Gets names
    </span>
  );
}

/** One place in a folder and the database it uses. depth is how far it stands in. */
function Row(props: {
  icon: IconName;
  name: string;
  note?: ComponentChildren;
  depth?: number;
  children: ComponentChildren;
}) {
  return (
    <li class="editors-row" style={{ "--depth": props.depth ?? 0 }}>
      <span class="editors-row-name">
        <Icon name={props.icon} />
        <span>
          <T text={props.name} />
          {props.note && <span class="field-hint">{props.note}</span>}
        </span>
      </span>
      {props.children}
    </li>
  );
}

/** The rules of the rule file, one row for each alias they name, with the database it stands for here. */
function RuleRows(props: { grant: EditorGrant; conns: ConnectionView[] }) {
  const { grant } = props;
  const rules = grant.rules.rules ?? [];
  const aliases = new Set(rules.flatMap((rule) => [rule.target, ...(rule.also ?? [])]));
  for (const alias of Object.keys(grant.aliases ?? {})) aliases.add(alias);
  return (
    <>
      {[...aliases].sort().map((alias) => {
        const paths = rules
          .filter((rule) => rule.target === alias || rule.also?.includes(alias))
          .map(({ path }) => path);
        const target = grant.aliases?.[alias];
        return (
          <Row
            key={alias}
            icon="schema"
            name={paths.join(", ") || alias}
            depth={1}
            note={
              <>
                {paths.length ? "team rule, " : "no rule uses it, "}alias <T text={alias} />
                {!target && <span class="editors-missing">: no database yet, so no names</span>}
              </>
            }
          >
            <DatabasePicker
              id={`alias-${grant.root}-${alias}`}
              about={`alias ${alias}`}
              target={target}
              conns={props.conns}
              onChange={(chosen) => setAlias(grant, alias, chosen)}
            >
              {target && (
                <Btn about={`alias ${alias}`} onClick={() => void setAlias(grant, alias, null)}>
                  Clear
                </Btn>
              )}
            </DatabasePicker>
          </Row>
        );
      })}
    </>
  );
}

// ---- files and folders with a database of their own ------------------------------------

interface OwnRow {
  path: EditorPath;
  target: EditorTarget;
  /** What to show: the part of the path below the row it stands under. */
  name: string;
  depth: number;
}

/** The files and folders of a grant with a database of their own, each below the nearest folder that has one. */
function ownRows(grant: EditorGrant): OwnRow[] {
  const entries = (some: Record<string, EditorTarget> | null, folder: boolean) =>
    Object.entries(some ?? {}).map(([path, target]) => ({ path: { path, folder }, target }));
  const all = [...entries(grant.folders, true), ...entries(grant.overrides, false)].sort((a, b) =>
    a.path.path < b.path.path ? -1 : 1,
  );
  const above: string[] = []; // the folders the current row lies in
  return all.map(({ path, target }) => {
    while (above.length && !path.path.startsWith(above.at(-1)! + "/")) above.pop();
    const row = { path, target, name: ownName(path, above.at(-1)), depth: 1 + above.length };
    if (path.folder && path.path !== ".") above.push(path.path);
    return row;
  });
}

/** A path as a row shows it: below another row without that row's part, and a folder with a slash at its end. */
function ownName({ path, folder }: EditorPath, above?: string): string {
  if (path === ".") return "Everything in it";
  return path.slice(above ? above.length + 1 : 0) + (folder ? "/" : "");
}

/** Looks at the disk for the files and folders with a database of their own, again after each change. */
function useMissing(grant: EditorGrant): EditorMissing | undefined {
  const [missing, setMissing] = useState<EditorMissing>();
  const { root, revision } = grant;
  const hasOwn = ownRows(grant).length > 0;
  useEffect(() => {
    let isCurrent = true;
    if (!hasOwn) setMissing(undefined);
    else void missingPaths(root).then((found) => isCurrent && setMissing(found));
    return () => {
      isCurrent = false;
    };
  }, [root, revision, hasOwn]);
  return missing;
}

function OwnRows(props: { grant: EditorGrant; conns: ConnectionView[] }) {
  const { grant } = props;
  const missing = useMissing(grant);
  const isMissing = ({ path, folder }: EditorPath) =>
    missing?.paths.some((one) => one.path === path && one.folder === folder);
  return (
    <>
      {missing?.unchecked && (
        <li class="field-hint">
          Whether these files and folders are still there could not be checked. {missing.unchecked}
        </li>
      )}
      {ownRows(grant).map(({ path, target, name, depth }) => {
        const about = path.path === "." ? "the whole folder" : ownName(path);
        return (
          <Row
            key={about}
            icon={path.folder ? "folder" : "query"}
            name={name}
            depth={depth}
            note={
              path.path === "." ? (
                "chosen in the editor, instead of the above"
              ) : isMissing(path) ? (
                <span class="editors-missing">not there now; clear it if it is gone for good</span>
              ) : undefined
            }
          >
            <DatabasePicker
              id={`own-${grant.root}-${about}`}
              about={about}
              target={target}
              conns={props.conns}
              onChange={(chosen) => setPath(grant, path, chosen)}
            >
              <Btn about={about} onClick={() => void setPath(grant, path, null)}>
                Clear
              </Btn>
            </DatabasePicker>
          </Row>
        );
      })}
    </>
  );
}

/** What was typed as a path: a last part without a dot, or a slash at the end, means a folder. */
function typedPath(text: string): EditorPath | undefined {
  const path = text.trim().replaceAll("\\", "/");
  const bare = path.replace(/\/+$/, "");
  if (!bare) return undefined;
  return { path: bare, folder: bare !== path || !bare.split("/").at(-1)!.includes(".") };
}

/** Gives another file or folder a database of its own. */
function AddPath(props: { grant: EditorGrant; conns: ConnectionView[] }) {
  const { grant } = props;
  const [isOpen, setOpen] = useState(false);
  const [text, setText] = useState("");
  const path = typedPath(text);
  if (!isOpen)
    return (
      <div class="actions">
        <Btn about={grant.rootLabel} onClick={() => setOpen(true)}>
          Add a file or folder…
        </Btn>
        <span class="field-hint">Quicker in the editor: right-click it and choose its database there.</span>
      </div>
    );
  const add = async (target: EditorTarget) => {
    if (!path || !(await setPath(grant, path, target))) return;
    setText("");
    setOpen(false);
  };
  return (
    <div class="editors-add" role="group" aria-label="Add a file or folder">
      <TextField
        id={`add-${grant.root}`}
        label="File or folder"
        value={text}
        onInput={setText}
        hint={
          !path
            ? "Its path inside the folder, such as reports/daily.sql or reports."
            : path.folder
              ? `Everything in the folder ${path.path}`
              : `Only the file ${path.path}`
        }
      />
      {path && (
        <DatabasePicker
          id={`add-${grant.root}-database`}
          about={path.path}
          target={undefined}
          conns={props.conns}
          onChange={add}
        />
      )}
      <Btn onClick={() => setOpen(false)}>Cancel</Btn>
    </div>
  );
}

// ---- the editor's menu -------------------------------------------------------------------

/** Databases that nothing uses now but the editor's menu offers for this folder's files. */
function MenuChoices(props: { grant: EditorGrant; conns: ConnectionView[] }) {
  const { grant, conns } = props;
  const choices = grant.choices ?? [];
  return (
    <details class="editors-menu" open={choices.length > 0}>
      <summary>More databases for the editor's menu</summary>
      <p class="field-hint">
        Right-clicking a file or folder in the editor offers every database named above, and these.
      </p>
      <ul class="editors-chips" aria-label={`Offered for ${vis(grant.rootLabel)}`}>
        {choices.map((target) => (
          <li key={targetWords(target)}>
            <TargetName target={target} conns={conns} />
            <Btn
              about={targetWords(target)}
              onClick={() =>
                void setChoices(
                  grant,
                  choices.filter((one) => one !== target),
                )
              }
            >
              Remove
            </Btn>
          </li>
        ))}
      </ul>
      <DatabasePicker
        id={`offer-${grant.root}`}
        about="the editor's menu"
        target={undefined}
        conns={conns}
        placeholder="Offer another database"
        onChange={(target) => setChoices(grant, [...choices, target])}
      />
    </details>
  );
}

// ---- rules --------------------------------------------------------------------------------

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

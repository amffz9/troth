// Mirrors internal/api and internal/model. The window holds no rules: every
// state word, refusal and reason arrives in these shapes and is shown as given.

export type Transport =
  | "disconnected"
  | "connecting"
  | "engine-silent"
  | "login-refused"
  | "certificate-refused"
  | "connected"
  | "unreachable";
export type Availability = "unknown" | "online" | "not-ready" | "blocked";
export type IdentityState = "unknown" | "matching" | "changed" | "not-listed";
export type UnitState =
  "not-loaded" | "loading" | "read" | "stale" | "failed" | "no-longer-listed" | "dropped";
export type MarkKind = "" | "read" | "stale" | "partial" | "inconsistent";
/** A database's own setting for queries; empty follows its connection. */
export type Access = "" | "read-only" | "writable";
export type Coverage = "unproven" | "full";
export type TLSPolicy = "verify" | "pin-first-use" | "trust-unverified";
export type EndState = "resolved" | "not-accessible" | "outside-scope" | "missing" | "unknown";
export type DefinitionState = "absent" | "present" | "hidden";
export type PartKind = "column" | "expression" | "not-accessible";

export interface Mark {
  kind: MarkKind;
  at?: string;
  reasons: string[] | null;
}
export interface Decision {
  allow: boolean;
  reason?: string;
}
export interface Unit {
  state: UnitState;
  mark: Mark;
  attempt?: number;
  error?: string;
}

export interface Profile {
  id: string;
  label: string;
  colour: string;
  glyph: string;
  engine: string;
  host: string;
  port: number;
  explicitTLSName?: boolean;
  tlsName?: string;
  tlsPolicy: TLSPolicy;
  pinnedCert?: string;
  user: string;
  windowsAuth?: boolean;
  /** Lets queries change data. Without it the connection is read-only. */
  allowChanges?: boolean;
  /** A word of the user's own, shown beside the name. It decides nothing. */
  tag?: string;
  namedDatabases?: string[] | null;
  onlyLoadNamed?: boolean;
  showUnselected?: boolean;
  refreshMode?: "manual" | "focus";
  /** The database file, for an engine that opens a file. */
  file?: string;
  /** Minutes without use after which the connection ends; 0 or absent never. */
  idleMinutes?: number;
  /** Keeps no text of this connection's queries on disk. */
  dontKeepQueries?: boolean;
  /** Connects when Troth starts, without being asked. */
  connectAtStart?: boolean;
}

/** How an engine differs from the others (model.EngineInfo). */
export interface EngineInfo {
  id: string;
  name: string;
  /** Offered in a new connection; 0 for an engine without a server. */
  defaultPort: number;
  /** It opens a file, and has no address, login or certificate. */
  fileBased: boolean;
  /** A database holds schemas, and those hold the tables. */
  schemas: boolean;
  /** One statement can name another database of the same server. */
  crossDatabase: boolean;
}

export interface ServerInfo {
  serverName: string;
  version: string;
  edition: string;
  principal: string;
  isSysadmin: boolean;
  peerAddress: string;
  tlsState: string;
  certSha256: string;
  canListAll: boolean;
}

export interface DatabaseView {
  id: string;
  name: string;
  /** Whether queries may only read here: its own setting, or else the connection's. */
  readOnly: boolean;
  /** Its exception to the connection's setting, or empty. */
  ownAccess: Access;
  /** The word shown beside it: its own, or else the connection's. */
  tag: string;
  ownTag: string;
  /** Advances when everything held for this database is thrown away. Views of different generations never go together. */
  generation?: number;
  identity: IdentityState;
  /** From connecting until it was checked and its names were read. */
  opening: boolean;
  availability: Availability;
  engineState: string;
  coverage: Coverage;
  names: Unit;
  counts: string;
  show: Decision;
  read: Decision;
  search: Decision;
  /** Set while another database than before answers and can be accepted. */
  difference: DatabaseDifference | null;
  /** Set while "Read all details" runs here. listed is 0 until the name list is there. */
  detailsLoad: { done: number; listed: number } | null;
}

/** What came of "Read all details", in objects. Those in none of the counts were not reached. */
export interface DetailsLoaded {
  listed: number;
  read: number;
  alreadyHeld: number;
  failed: number;
  stopped: boolean;
  /** A sentence: why the database could not be read any further. */
  reason?: string;
}

/** Both certificates of a change that waits for the user, by their hex SHA-256. */
export interface CertificateChange {
  remembered: string;
  presented: string;
}

export interface ConnectionView {
  profile: Profile;
  transport: Transport;
  since: string;
  message: string;
  server: ServerInfo | null;
  certificateChange: CertificateChange | null;
  needsPassword: boolean;
  storedPassword?: boolean;
  needsReview: boolean;
  /** How its engine differs from the others. */
  engine: EngineInfo;
  databases: DatabaseView[] | null;
}

export interface DatabaseEvidence {
  name: string;
  guid: string | null;
  createDate: string;
  state: string;
  serverName: string;
  /** Why this evidence proves less than its fields suggest, in a sentence. */
  note?: string;
}

export interface DatabaseDifference {
  before: DatabaseEvidence;
  beforeSince: string;
  now: DatabaseEvidence;
  differences: string[] | null;
  /** Sent back when accepting, so that only what was shown is accepted. */
  token: string;
}

export interface ObjectKey {
  db: string;
  class: string;
  id?: string;
  namespace?: string;
  name?: string;
  signature?: string;
  parent?: string;
  created?: string;
}
export interface DbObject {
  key: ObjectKey;
  schema: string;
  name: string;
  modifiedHint?: string;
}
export interface Schema {
  key: ObjectKey;
  name: string;
}
export interface EdgeEnd {
  state: EndState;
  objectId: string;
  key: ObjectKey;
  /** The database of an end outside the one read, where the engine says which. */
  database?: string;
  schema?: string;
  name?: string;
  columns: string[] | null;
  reason?: string;
}
export interface Edge {
  key: ObjectKey;
  name: string;
  from: EdgeEnd;
  to: EdgeEnd;
  onDelete: string;
  onUpdate: string;
  disabled: boolean;
  trusted: boolean;
}
export interface UnreadKind {
  kind: string;
  count: number;
  note?: string;
}
export interface Definition {
  state: DefinitionState;
  text?: string;
}
export interface Column {
  key: ObjectKey;
  ordinal: number;
  name: string;
  type: string;
  nullable: boolean;
  collation?: string;
  /** numbering says where the values come from when the engine keeps no seed and step for the column. */
  identity?: { seed: string; increment: string; numbering?: string; always?: boolean };
  defaultName?: string;
  default: Definition;
  computed: Definition;
  persisted?: boolean;
}
export interface IndexPart {
  kind: PartKind;
  text: string;
  descending?: boolean;
  included?: boolean;
  /** The part's own collation, when the index compares with another than the column's. */
  collation?: string;
  /** Set when a column part covers only the column's first characters. */
  prefixLength?: number;
}
export interface Index {
  key: ObjectKey;
  name: string;
  type: string;
  unique: boolean;
  primaryKey: boolean;
  uniqueConstraint: boolean;
  disabled: boolean;
  parts: IndexPart[] | null;
  filter: Definition;
}
export interface Check {
  key: ObjectKey;
  name: string;
  definition: Definition;
  disabled: boolean;
}
export interface Trigger {
  key: ObjectKey;
  name: string;
  timing: string;
  events: string[] | null;
  disabled: boolean;
}
export interface Parameter {
  ordinal: number;
  name: string;
  type: string;
  output: boolean;
}
export interface ObjectDetail {
  object: DbObject;
  columns: Column[] | null;
  indexes: Index[] | null;
  checks: Check[] | null;
  triggers: Trigger[] | null;
  parameters: Parameter[] | null;
  synonymFor?: string;
  properties: Property[] | null;
  notShown: string[] | null;
}
export interface Property {
  name: string;
  value: string;
}

export interface ObjectRow {
  object: DbObject;
  state: UnitState;
  mark: Mark;
}
export interface NamesView {
  database: DatabaseView;
  history: boolean;
  schemas: Schema[] | null;
  objects: ObjectRow[] | null;
  notRead: UnreadKind[] | null;
}
export interface ObjectView {
  profile: string;
  database: DatabaseView;
  key: ObjectKey;
  unit: Unit;
  history: boolean;
  detail: ObjectDetail | null;
  foreignKeys: Edge[] | null;
  referencedBy: Edge[] | null;
  referencedByWording: string;
  edgesReadAt: string | null;
  /** The source the core holds, or DDL generated from the detail; null while there is neither. */
  source: SourceView | null;
}
export interface SourceView {
  unit: Unit;
  definition: Definition;
  generated: boolean;
  incomplete: string[] | null;
}
export interface SearchHit {
  profile: string;
  connection: string;
  database: string;
  readOnly: boolean;
  tag: string;
  object: DbObject;
  /** Set when a column of the object matches, not its name. */
  column: { name: string; type: string } | null;
  mark: Mark;
}
export interface SearchView {
  hits: SearchHit[] | null;
  total: number;
  coverage: string;
}
export interface Field {
  label: string;
  value: string;
}
export interface DetailsView {
  title: string;
  fields: Field[] | null;
  limits: string[] | null;
  statement: string;
}
export interface VerifyCheck {
  id: string;
  title: string;
  outcome: string;
  findings: string[] | null;
}
export interface VerifyView {
  /** The name of the database that was checked. */
  database: string;
  at: string;
  checks: VerifyCheck[] | null;
}
export interface CoreEvent {
  profile: string;
  database?: string;
  key?: ObjectKey;
  /** Set when only the view of this query has changed. */
  query?: string;
}
/** Events are numbered in the order the core sent them; replies carry the same numbers. */
export interface NumberedEvent {
  seq: number;
  event: CoreEvent;
  /** The user wants to close the window, and the program waits for an answer (closing.go). */
  closing?: boolean;
  /** Beside closing: the program is to end with its window. */
  ends?: boolean;
  /** The editor approvals may have changed (services.go). */
  editors?: boolean;
  /** The MCP state may have changed. */
  mcp?: boolean;
  /** An editor asks the window to show something, which stands in the batch. */
  opens?: boolean;
}

/** Something an editor asks the window to show. It comes again, with the same number, until it is taken. */
export interface WantedOpen {
  id: number;
  open: EditorOpen;
}

export interface Info {
  platform: { os: string; arch: string; modifier: "Ctrl" | "Cmd" };
  demo: boolean;
  version: string;
  /** The commit the program was built from and when it was made; absent in a build from outside git. */
  commit?: string;
  commitTime?: string;
  /** The build held changes that were not committed. */
  modified?: boolean;
  goVersion?: string;
}

/** How Troth goes on without its window (internal/shell/bridge_background.go). */
export interface BackgroundChoices {
  staysRunning: boolean;
  /** False until the user has chosen. */
  staysRunningChosen: boolean;
  startsAtSignIn: boolean;
  /** False where the system has no such entry, and in the demo. */
  canStartAtSignIn: boolean;
}

/** What a check for a newer version found (internal/update). */
export interface UpdateStatus {
  current: string;
  latest: string;
  newer: boolean;
  page: string;
}

// ---- queries (internal/api/query.go) ------------------------------------------

/** "ask" opens a transaction before the first change, "manual" before any statement, "each" none. */
export type TransactionMode = "ask" | "each" | "manual";
export type RunState = "running" | "done" | "failed" | "cancelled" | "finished-first" | "unknown";

export interface QueryView {
  id: string;
  profile: string;
  database: string;
  databaseName: string;
  right: QueryRight;
  transaction: TransactionView;
  run: QueryRun | null;
  notice: QueryNotice | null;
}
/** Whether the query may run, and how. */
export interface QueryRight {
  allow: boolean;
  reason?: string;
  readOnly: boolean;
  words?: string;
  warn: boolean;
  rights: string[] | null;
}
export interface TransactionView {
  mode: TransactionMode;
  open: boolean;
  since: string | null;
  rows: number;
  onlyRollback: boolean;
  ending: "" | "commit" | "rollback";
}
export interface QueryNotice {
  bad: boolean;
  title: string;
  text: string;
  /** SQL that shows the data concerned, or empty. */
  look: string;
}
export interface QueryRun {
  number: number;
  state: RunState;
  waiting: string;
  stopping: boolean;
  began: string;
  ended: string | null;
  limit: number;
  results: QueryResult[] | null;
  messages: RunMessage[] | null;
  /** What change of a row is under way after the run; the tab is busy meanwhile. */
  editing: string;
}
export interface QueryColumn {
  name: string;
  type: string;
  numeric: boolean;
}
export interface QueryResult {
  columns: QueryColumn[] | null;
  /** How many rows the program holds. */
  rows: number;
  /** One more row was really read. */
  more: boolean;
  database: string;
  mayBeElsewhere: boolean;
  /** The one table whose rows these are, when that is proven; noSource says why not. */
  source: ResultSource | null;
  noSource: string;
  /** Counts changes of held rows: fetched rows are old once it differs. */
  changes: number;
}
export interface ResultSource {
  database: string;
  databaseName: string;
  object: { key: ObjectKey; schema: string; name: string };
  /** The table's column for each column of the result, or "". */
  columns: string[] | null;
  key: { name: string; primary: boolean; columns: number[] | null } | null;
  links: ResultLink[] | null;
  /** Why rows of this result cannot be changed here, or "". */
  fixed: string;
}
export interface ResultLink {
  name: string;
  label: string;
  out: boolean;
  off: string;
}
export interface RunMessage {
  text: string;
  error: boolean;
  /** The text is SQL, as it was sent. */
  code: boolean;
  refused: boolean;
  outdated: boolean;
  /** In the text that was run; 0 if unknown. */
  line: number;
  from: number;
  to: number;
}
/** A value as text; null is NULL. */
export type QueryValue = string | null;
export interface QueryRows {
  rows: QueryValue[][] | null;
  cut: CutValue[] | null;
}
/** A value longer than what was sent of it. */
export interface CutValue {
  row: number;
  column: number;
  length: number;
}

/** The placeholders of a text, with what is wrong with the values given. */
export interface ParameterView {
  parameters: Parameter[] | null;
  /** Why the text cannot run with these values, or "". */
  missing: string;
}
export interface Parameter {
  /** As written: @Id, :id; ?1 for the first ?. */
  name: string;
  problem: string;
  given: boolean;
}
export interface RowWanted {
  run: number;
  result: number;
  row: number;
  /** The result's count of changes when the row was marked; a stale count is refused. */
  changes: number;
}
/** What can be done with one row; a non-empty text says why not. */
export interface RowActions {
  links: { link: number; label: string; off: string }[] | null;
  change: string;
  delete: string;
  add: string;
  cells: string[] | null;
  new: NewColumn[] | null;
}
export interface NewColumn {
  column: number;
  name: string;
  type: string;
  nullable: boolean;
  default: boolean;
}
export interface FollowedKey {
  profile: string;
  database: string;
  title: string;
  text: string;
}
export type RowEditKind = "update" | "delete" | "insert";
export interface CellValue {
  column: number;
  text: string;
  null: boolean;
}
export type ExportFormat = "csv" | "tsv" | "json" | "sql";
export interface Exported {
  path: string;
  rows: number;
  text: string;
  note: string;
  exists: boolean;
}
export interface ExportChoice {
  path: string;
  replace: boolean;
  cancelled: boolean;
  noDialog: boolean;
}

export interface Completion {
  from: number;
  to: number;
  expected: string;
  items: Suggestion[] | null;
  more: number;
  notes: string[] | null;
  left: LeftOut[] | null;
}
export type SuggestionKind =
  | "column"
  | "columns"
  | "table"
  | "view"
  | "synonym"
  | "function"
  | "procedure"
  | "with"
  | "alias"
  | "schema"
  | "database"
  | "join"
  | "keyword"
  | "type";
export interface Suggestion {
  kind: SuggestionKind;
  label: string;
  insert: string;
  type: string;
  source: string;
  facts: string[] | null;
  again: boolean;
  /** A function the engine has of its own, known without a database. */
  builtIn?: boolean;
}
export interface LeftOut {
  what: string;
  reason: string;
}

/** The texts of query tabs, as the program keeps them. */
export interface SavedQueries {
  off: boolean;
  queries: SavedQuery[] | null;
}
export interface SavedQuery {
  title: string;
  profile: string;
  database: string;
  place: string;
  text: string;
  closed: string | null;
  /** Set for a text that an assistant suggested: what it called itself, and why. */
  suggested?: { assistant: string; why: string } | null;
}

// ---- changes of structure (internal/api/change.go, internal/change) --------------

export type ChangeKind =
  | "create-table"
  | "rename-table"
  | "drop-table"
  | "add-column"
  | "alter-column"
  | "rename-column"
  | "drop-column"
  | "add-primary-key"
  | "drop-primary-key"
  | "add-unique"
  | "drop-unique"
  | "add-foreign-key"
  | "drop-foreign-key"
  | "add-check"
  | "drop-check"
  | "create-index"
  | "drop-index";
/** Whether Troth runs a change on an engine, writes a script only, or does not know how. */
export type ChangeMark = "direct" | "script" | "unsupported";
export interface ChangeIdentity {
  seed: string;
  increment: string;
}
export interface TableColumn {
  name: string;
  type: string;
  nullable: boolean;
  default: string;
  identity?: ChangeIdentity;
}
export interface Change {
  kind: ChangeKind;
  table?: ObjectKey;
  createTable?: {
    schema: string;
    name: string;
    columns: TableColumn[];
    primaryKey: string[] | null;
    primaryKeyName: string;
  };
  renameTable?: { newName: string };
  addColumn?: TableColumn;
  alterColumn?: {
    column: string;
    type: string;
    nullable: boolean;
    default: string;
    addIdentity?: ChangeIdentity;
  };
  renameColumn?: { column: string; newName: string };
  dropColumn?: { name: string };
  addKey?: { name: string; columns: string[] };
  addForeignKey?: {
    name: string;
    columns: string[];
    refSchema: string;
    refTable: string;
    refColumns: string[];
    onDelete: string;
    onUpdate: string;
  };
  addCheck?: { name: string; expression: string };
  createIndex?: {
    name: string;
    columns: Array<{ name: string; descending: boolean }>;
    unique: boolean;
    include: string[] | null;
    filter: string;
  };
  drop?: { name: string };
}
export interface ChangeSupport {
  kind: ChangeKind;
  title?: string;
  mark: ChangeMark;
  note?: string;
}
export interface ChangeFeatures {
  schemas: boolean;
  actions: string[] | null;
  include: boolean;
  filter: boolean;
  descending: boolean;
  identity: boolean;
  maxName: number;
  identityFor?: string;
}
export interface ChangeTable {
  schema: string;
  name: string;
  columns: string[];
  primary: string[];
}
export interface ChangeOptions {
  engine: string;
  engineName: string;
  connection: string;
  database: string;
  refused?: string;
  runs: boolean;
  operations: ChangeSupport[] | null;
  types: string[] | null;
  features: ChangeFeatures;
  defaultSchema: string;
  schemas: string[];
  tables: ChangeTable[];
}
export interface ChangeStep {
  role: "begin" | "change" | "commit";
  about: string;
  sql: string;
  inTransaction: boolean;
}
export interface ChangeProblem {
  field?: string;
  text: string;
}
export interface PlanView {
  id?: string;
  title: string;
  connection: string;
  server: string;
  database: string;
  engine: string;
  mark: ChangeMark | "";
  why?: string;
  canRun: boolean;
  noRun?: string;
  warnings: string[];
  steps: ChangeStep[];
  script: string;
  reverse?: string;
  reverseNote?: string;
  problems: ChangeProblem[];
  readAt?: string;
}
export type OutcomeState = "refused" | "rolled-back" | "committed" | "partly-committed" | "unknown";
export interface StepOutcome {
  about: string;
  state: "done" | "failed" | "rolled-back" | "not-run" | "unknown";
  messages: string[];
}
export interface PlanOutcome {
  state: OutcomeState;
  summary: string;
  replan: boolean;
  steps: StepOutcome[];
  database: string;
  refreshed?: string;
}

// ---- AI assistants (internal/api/mcp.go) -------------------------------------

export interface MCPStop {
  at: string;
  reason: string;
}
/** One approved database, and whether assistants can read its held structure now. */
export interface MCPDatabase {
  profile: string;
  database: string;
  connection: string;
  name: string;
  approved: string;
  shared: boolean;
  problem?: string;
  identityChanged: boolean;
  missing: boolean;
}
export interface MCPCall {
  tool: string;
  database?: string;
  at: string;
  refused: boolean;
}
/** One assistant connected through `troth mcp`. Client and version are what it called itself. */
export interface MCPSession {
  id: string;
  client: string;
  clientVersion: string;
  protocol: string;
  since: string;
  calls: number;
  lastTool?: string;
  lastAt?: string;
  recent: MCPCall[];
}
/** A query an assistant suggested, without its text. All but the ids is the assistant's own words. */
export interface MCPSuggestion {
  id: string;
  profile: string;
  database: string;
  assistant: string;
  title: string;
  why: string;
  at: string;
}
export interface MCPSuggestedSQL extends MCPSuggestion {
  sql: string;
}
export interface MCPState {
  enabled: boolean;
  connected: boolean;
  databases: MCPDatabase[];
  sessions: MCPSession[];
  /** The queries that wait for the user, the oldest first. */
  suggestions: MCPSuggestion[];
  stopped: MCPStop | null;
  /** The program and arguments that start Troth's MCP side, for the user to copy. */
  command?: string[];
  problem?: string;
}

// The editor link (internal/api/editor.go, internal/shell/bridge_editors.go).
/** A database an editor folder is bound to, with further databases its names may use. */
export interface EditorTarget {
  profile: string;
  database: string;
  also: string[] | null;
}
export interface EditorRule {
  path: string;
  target: string;
  also: string[] | null;
  line: number;
}
export interface EditorRules {
  fingerprint: string;
  rules: EditorRule[] | null;
}
/** A rule file that differs from the reviewed one, and what the difference touches. */
export interface EditorRulesChange {
  rules: EditorRules;
  aliases: string[] | null;
  paths: string[] | null;
  /** Set when the new file cannot be read; there is nothing to review then. */
  problem?: string;
}
export interface EditorGrant {
  root: string;
  rootLabel: string;
  client: string;
  approved: string;
  target: EditorTarget;
  aliases: Record<string, EditorTarget> | null;
  overrides: Record<string, EditorTarget> | null;
  /** Folders with a database of their own; "." is the whole folder, before its default. */
  folders: Record<string, EditorTarget> | null;
  /** Further databases the editor's menu may give to files and folders. */
  choices: EditorTarget[] | null;
  /** The editors that have the folder open now. */
  connected: string[] | null;
  rules: EditorRules;
  changed: EditorRulesChange | null;
  revision: number;
}
/** The files and folders with a database of their own that are not on disk now. */
export interface EditorMissing {
  paths: EditorPath[];
  /** Why nothing could be looked at. */
  unchecked?: string;
}
/** A file or folder of an approved folder, by its path inside it. */
export interface EditorPath {
  path: string;
  folder: boolean;
}
/** "PhpStorm wants to use Troth for C:\work\shop", or for some files and folders of it. */
export interface EditorRequest {
  id: string;
  root: string;
  rootLabel: string;
  client: string;
  /** Set when the editor asks for a database for these files and folders only. */
  paths?: EditorPath[];
  at: string;
  expires: string;
  rules: EditorRules | null;
}
export interface EditorsView {
  /** Why there is no editor link; absent when it runs. */
  off?: string;
  requests: EditorRequest[] | null;
  grants: EditorGrant[] | null;
}
/** An editor asks the window to show an object, or a statement. It never asks it to run. */
export interface EditorOpen {
  kind: "object" | "preview" | "request";
  root: string;
  client: string;
  profile: string;
  database: string;
  schema?: string;
  name?: string;
  preview?: { text: string; file: string; complete: boolean; reasons: string[] | null };
}

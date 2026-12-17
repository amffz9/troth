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
export type IdentityState = "not-approved" | "matching" | "changed" | "cannot-verify" | "not-listed";
export type UnitState =
  "not-loaded" | "loading" | "read" | "stale" | "failed" | "no-longer-listed" | "dropped";
export type MarkKind = "" | "read" | "stale" | "partial" | "inconsistent";
export type Environment = "" | "dev" | "staging" | "live";
export type Coverage = "unproven" | "full";
export type TLSPolicy = "verify" | "pin-first-use" | "trust-unverified";
export type ApprovalGroup = "changed" | "renamed" | "new" | "cannot-verify" | "not-listed" | "unchanged";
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
  tlsName?: string;
  tlsPolicy: TLSPolicy;
  pinnedCert?: string;
  user: string;
  principal?: string;
  namedDatabases?: string[] | null;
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
  environment: Environment;
  identity: IdentityState;
  availability: Availability;
  engineState: string;
  coverage: Coverage;
  names: Unit;
  counts: string;
  introspection: Introspection;
  show: Decision;
  read: Decision;
  search: Decision;
}

/** How much of the structure behind the names is held. The numbers are about now. */
export interface Introspection {
  running: boolean;
  /** Stop was asked; the last batch is being read. */
  stopping: boolean;
  total: number;
  /** Read, and nothing known that makes them old. */
  current: number;
  failed: number;
  /** Why the last run ended before everything was read. */
  note: string;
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
  needsReview: boolean;
  databases: DatabaseView[] | null;
}

export interface ProfileInput {
  profile: Profile;
  password: string;
  savePassword: boolean;
}

export interface DatabaseEvidence {
  name: string;
  guid: string | null;
  createDate: string;
  state: string;
  serverName: string;
}

export interface ApprovalRow {
  id: string;
  group: ApprovalGroup;
  approved: DatabaseEvidence | null;
  observed: DatabaseEvidence | null;
  differences: string[] | null;
  strength: string;
  environment: Environment;
  canApprove: boolean;
  /** Why the row cannot be approved, or what approving it means; shown as given. */
  reason?: string;
  evidenceToken: string;
  approvedAt?: string;
}
export interface ApprovalView {
  profile: string;
  principal: string;
  rows: ApprovalRow[] | null;
}
export interface ApproveItem {
  id: string;
  evidenceToken: string;
  environment: Environment;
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
  identity?: { seed: string; increment: string };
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
  environment: Environment;
  object: DbObject;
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
}
/** Events are numbered in the order the core sent them; replies carry the same numbers. */
export interface NumberedEvent {
  seq: number;
  event: CoreEvent;
}

export interface Info {
  platform: { os: string; arch: string; modifier: "Ctrl" | "Cmd" };
  demo: boolean;
  version: string;
}

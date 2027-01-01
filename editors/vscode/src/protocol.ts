// Shapes of the troth/ requests and notifications (internal/editor/README.md).
// Plain types only: nothing here imports vscode, so the unit tests can use it.

export type State =
  | 'bound'
  | 'not-running'
  | 'unsupported'
  | 'no-root'
  | 'unmapped'
  | 'unbound'
  | 'no-target'
  | 'pending'
  | 'rules-unknown'
  | 'rules-invalid'
  | 'suspended'
  | 'unbound-alias'
  | 'unavailable';

export type Action =
  | 'none'
  | 'start-troth'
  | 'connect-workspace'
  | 'bind-folder'
  | 'wait'
  | 'send-rules'
  | 'fix-rules'
  | 'review-in-troth'
  | 'bind-alias-in-troth'
  | 'open-troth';

export interface TargetView {
  profile: string;
  database: string;
  connection?: string;
  databaseName?: string;
  readOnly: boolean;
  also: string[];
}

export interface Status {
  state: State;
  reason: string;
  action: Action;
  root?: string;
  rootLabel?: string;
  file?: string;
  language?: string;
  target?: TargetView;
  catalog?: { freshness: 'current' | 'stale' | 'partial' | 'not-read'; notes: string[] };
  request?: string;
  /** The dialect the user chose for a file that has no database, and where: "the folder reports". */
  dialect?: { name: string; from: string };
}

export interface Candidate {
  source: string;
  alias?: string;
  pattern?: string;
  line?: number;
  won: boolean;
  reason: string;
  target?: TargetView;
}

export interface Explain extends Status {
  candidates: Candidate[];
  rules?: { fingerprint: string; reviewed: boolean; missing: boolean; problem?: string; aliases: string[]; paths: string[] };
}

export interface BindingResult {
  state: State;
  reason: string;
  request?: string;
  root?: string;
}

/** A file or folder as troth/choices, troth/choose and troth/requestBinding take it. */
export interface PathParam {
  uri: string;
  folder: boolean;
}

/** One whole database approved for the root, as the menu offers it. */
export interface ChoiceView {
  id: string;
  connection: string;
  database: string;
  also: string[];
  readOnly: boolean;
  default: boolean;
  aliases: string[];
  problem?: string;
}

/** What a file or folder has now, and what it would have without its own choice. */
export interface PathView {
  path: string;
  folder: boolean;
  own?: string;
  applies: string;
  from: string;
  without?: string;
  withoutFrom?: string;
}

/** The answer to troth/shareRule: the rule file with one more rule. */
export interface ShareRuleResult {
  text: string;
}

/** The answer to troth/choices and troth/choose. */
export interface ChoicesResult {
  state: State;
  reason: string;
  action: Action;
  root?: string;
  rootLabel?: string;
  choices: ChoiceView[];
  paths: PathView[];
}

export interface PreviewResult {
  text: string;
  uri: string;
  file?: string;
  target?: TargetView;
  rule?: string;
  complete: boolean;
  runnable: boolean;
  reasons: string[];
  shown: boolean;
}

export type LinkState = 'running' | 'not-running' | 'restart-needed';

export interface StatusChanged {
  reason: 'grants' | 'catalog' | 'rules' | 'link';
  state?: LinkState;
  message?: string;
}

export interface Builder {
  method: string;
  argument: number;
  kind: 'table' | 'columns' | 'condition' | 'raw';
}

/** An action of textDocument/codeAction: its edit is for one version of one document (internal/editor/lsp/codeaction.go). */
export interface CodeActionAnswer {
  title: string;
  kind: string;
  edit: { documentChanges: { textDocument: { uri: string; version: number }; edits: WireEdit[] }[] };
}

export interface WireEdit {
  range: { start: WirePosition; end: WirePosition };
  newText: string;
}

export interface WirePosition {
  line: number;
  character: number;
}

export const ERROR_UNKNOWN_METHOD = -32601;
export const ERROR_INVALID_PARAMS = -32602;
export const ERROR_NOT_RUNNING = -32901;
export const ERROR_CONTENT_MODIFIED = -32801;
export const ERROR_REFUSED = -32902;

/** The answer to troth/startProgram, which the proxy gives itself (internal/editor/link/start.go). */
export interface StartResult {
  started: boolean;
  /** Why Troth was not started, as a sentence for the user. */
  reason?: string;
  /** There is no Troth on this computer to start. */
  notInstalled?: boolean;
}

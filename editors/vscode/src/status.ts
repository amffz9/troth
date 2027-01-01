// The words for each state of the README's state/action table.

import type { Action, LinkState, State, Status } from './protocol.ts';

export type Severity = 'normal' | 'warning' | 'error';

export interface Shown {
  text: string;
  tooltip: string;
  severity: Severity;
  /** What a click should offer first. */
  action: Action;
}

const DOT = ' \u00b7 ';

/** What every text of the status bar begins with. */
export const PREFIX = 'Troth' + DOT;

function freshnessWord(f: string | undefined): string {
  switch (f) {
    case 'stale':
      return 'Stale';
    case 'partial':
      return 'Partial';
    case 'not-read':
      return 'Not read yet';
    default:
      return '';
  }
}

/** Status bar content for a status answer. */
export function describe(s: Status): Shown {
  const reason = s.reason ?? '';
  const t = (text: string, severity: Severity, action: Action = s.action, tip = reason): Shown => ({ text: PREFIX + text, tooltip: tip, severity, action });
  switch (s.state) {
    case 'bound': {
      const parts: string[] = [];
      const target = s.target;
      if (target) {
        const name = [target.connection, target.databaseName].filter((x) => !!x).join(' / ');
        parts.push(name !== '' ? name : 'Bound');
        if (target.readOnly) parts.push('Read-only');
      } else {
        parts.push('Bound');
      }
      const fresh = freshnessWord(s.catalog?.freshness);
      if (fresh !== '') parts.push(fresh);
      const notes = s.catalog?.notes ?? [];
      const tip = [reason, ...notes].filter((x) => x !== '').join('\n');
      return { text: PREFIX + parts.join(DOT), tooltip: tip, severity: fresh === '' ? 'normal' : 'warning', action: 'none' };
    }
    case 'not-running':
      return t('Troth is not running', 'warning', 'start-troth', reason || 'Start Troth to get names.');
    case 'unsupported':
    case 'no-root':
      return t('No names for this file', 'normal', 'none');
    case 'unmapped':
      return t('Connect workspace', 'warning', 'connect-workspace');
    case 'unbound':
    case 'no-target':
      return t('Not connected', 'warning', 'bind-folder', reason || 'Connect this folder to a database: Troth: Connect Folder.');
    case 'pending':
      return t('Approve in Troth', 'warning', 'wait', reason || 'Approve this folder in Troth.');
    case 'rules-unknown':
      return t('Reading rules', 'normal', 'send-rules');
    case 'rules-invalid':
      return t('Rule file problem', 'error', 'fix-rules');
    case 'suspended':
      return t('Rules changed: review in Troth', 'warning', 'review-in-troth', reason || 'The rule file changed and must be reviewed in Troth.');
    case 'unbound-alias':
      return t('Rule needs a target in Troth', 'warning', 'bind-alias-in-troth', reason || "A rule's alias has no target yet. Choose one in Troth.");
    case 'unavailable':
      return t('Unavailable', 'warning', 'open-troth');
    default:
      return t('Unknown state', 'warning', 'none');
  }
}

/** What the extension shows when the link itself has a state (statusChanged / initialize). */
export function describeLink(state: LinkState, message?: string): Shown | undefined {
  switch (state) {
    case 'restart-needed':
      return { text: PREFIX + 'Restart needed', tooltip: message || 'Troth came up; restart the language server to get names.', severity: 'warning', action: 'none' };
    case 'not-running':
      return { text: PREFIX + 'Troth is not running', tooltip: message || 'Start Troth to get names.', severity: 'warning', action: 'start-troth' };
    default:
      return undefined;
  }
}

/** Adds the dialect the user chose for a file without a database. */
export function withDialectNamed(shown: Shown, dialect: Status['dialect']): Shown {
  if (!dialect) return shown;
  return { ...shown, text: shown.text + DOT + dialect.name, tooltip: `${shown.tooltip}\nIts SQL is read as ${dialect.name}, chosen for ${dialect.from}.`.trim() };
}

/** One line telling the user what to do next, for a click on the item or the Quick Pick header. */
export function advice(state: State, action: Action, reason: string): string {
  switch (action) {
    case 'start-troth':
      return 'Troth is not running. Start it to get names.';
    case 'connect-workspace':
      return reason || 'Troth cannot place this folder: its path or WSL distribution is unknown.';
    case 'bind-folder':
      return 'This folder is not connected to a database yet. Choose Connect Folder.';
    case 'wait':
      return 'Approve this folder in Troth.';
    case 'send-rules':
      return 'Troth is waiting for the rule file; it was sent again.';
    case 'fix-rules':
      return reason || 'The rule file has a problem.';
    case 'review-in-troth':
      return 'The rule file changed. Review the change in Troth; no names are given until then.';
    case 'bind-alias-in-troth':
      return reason || "A rule's alias needs a target. Choose one in Troth.";
    case 'open-troth':
      return reason || 'Open Troth to check the connection.';
    default:
      return state === 'bound' ? '' : reason;
  }
}

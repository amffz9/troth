// What Troth's view in the side bar says of each workspace folder, from the
// answer to troth/status.
// Plain types only: nothing here imports vscode, so the unit tests can use it.

import type { State, Status } from './protocol.ts';
import { PREFIX, describe, withDialectNamed, type Severity } from './status.ts';

/**
 * What the view shows: the folders, or for any other state a text with what
 * can be done (viewsWelcome in package.json, by the context key troth.sideBar).
 */
export type SideBarState = 'folders' | 'no-folder' | 'not-found' | 'remote' | 'starting' | 'not-running';

/** Which actions a folder gets (the menus in package.json, by viewItem). */
export type FolderKind = 'connected' | 'notConnected' | 'notPlaced';

export interface FolderRow {
  description: string;
  tooltip: string;
  /** One of VS Code's own icons. */
  icon: string;
  severity: Severity;
  kind: FolderKind;
}

const KINDS: Partial<Record<State, FolderKind>> = { unbound: 'notConnected', pending: 'notConnected', unmapped: 'notPlaced', 'no-root': 'notPlaced', unsupported: 'notPlaced' };

const ICONS: Partial<Record<State, string>> = { unbound: 'debug-disconnect', pending: 'watch' };

const ICON_BY_SEVERITY: Record<Severity, string> = { normal: 'database', warning: 'warning', error: 'error' };

/** The row of a folder, in the words of the status bar. */
export function folderRow(status: Status | undefined): FolderRow {
  if (!status) return { description: 'No answer', tooltip: 'Troth did not answer. It is asked again when something changes.', icon: 'warning', severity: 'warning', kind: 'notPlaced' };
  if (status.state === 'unsupported') {
    // A Troth from before this view knows the status of files only.
    return { description: 'Update Troth to see its database', tooltip: 'The Troth that is running cannot say this of a folder yet.', icon: 'info', severity: 'normal', kind: 'connected' };
  }
  const shown = withDialectNamed(describe(status), status.dialect);
  const words = shown.text.slice(PREFIX.length);
  return {
    description: status.state === 'unavailable' ? [databaseOf(status), words].filter((part) => part !== '').join(' \u00b7 ') : words,
    tooltip: shown.tooltip,
    icon: ICONS[status.state] ?? ICON_BY_SEVERITY[shown.severity],
    severity: shown.severity,
    kind: KINDS[status.state] ?? 'connected',
  };
}

/** "connection / database", of a database that cannot be used now. */
function databaseOf(status: Status): string {
  return [status.target?.connection, status.target?.databaseName].filter((name) => !!name).join(' / ');
}

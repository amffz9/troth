// The rows of the menu "Choose Database", from the answer to troth/choices.
// Plain types only: nothing here imports vscode, so the unit tests can use it.

import type { ChoicesResult, ChoiceView, PathView } from './protocol.ts';

/** What picking a row does. */
export type Pick = { choose: string } | 'clear' | 'other' | 'dialect' | 'share' | 'actions';

export interface Row {
  label: string;
  description: string;
  detail?: string;
  /** Undefined for a heading, which cannot be picked. */
  pick?: Pick;
}

const TICK = '$(check) ';
const NO_TICK = '$(blank) ';

/** "reports/", "reports/daily.sql" or "3 files and folders". */
export function pathsTitle(paths: PathView[]): string {
  const only = paths.length === 1 ? paths[0] : undefined;
  if (!only) return `${paths.length} files and folders`;
  if (only.path === '.') return 'the whole folder';
  return only.folder ? only.path + '/' : only.path;
}

/** What applies now, for the title of the menu. */
export function appliesNow(paths: PathView[]): string {
  const [first, ...others] = paths;
  if (!first) return '';
  if (others.some((p) => p.applies !== first.applies || p.from !== first.from)) return 'They have different databases now';
  return first.applies ? `Now ${first.applies}, from ${first.from}` : first.from;
}

function choiceRow(c: ChoiceView, paths: PathView[], severalConnections: boolean): Row {
  const isOwn = paths.length > 0 && paths.every((p) => p.own === c.id);
  const facts = [
    severalConnections ? '' : c.connection,
    c.also.length ? `also reads ${c.also.join(', ')}` : '',
    c.default ? 'default' : '',
    c.aliases.length ? `alias ${c.aliases.join(', ')}` : '',
    c.readOnly ? 'read-only' : '',
  ];
  return {
    label: (isOwn ? TICK : NO_TICK) + c.database,
    description: facts.filter((fact) => fact !== '').join(' \u00b7 '),
    detail: c.problem || undefined,
    // Picking the ticked one takes the choice away again.
    pick: isOwn ? 'clear' : { choose: c.id },
  };
}

/** The approved databases, under their connection when there are several, then what else can be done. */
export function menuRows(answer: ChoicesResult, withActions = false): Row[] {
  const { choices, paths } = answer;
  const connections = [...new Set(choices.map((c) => c.connection))];
  const rows: Row[] = [];
  for (const connection of connections) {
    if (connections.length > 1) rows.push({ label: connection, description: '' });
    rows.push(...choices.filter((c) => c.connection === connection).map((c) => choiceRow(c, paths, connections.length > 1)));
  }
  rows.push({ label: '', description: '' });
  const chosen = paths.filter((p) => p.own !== undefined);
  if (chosen.length) rows.push({ label: NO_TICK + 'Clear Choice', description: afterClearing(chosen), pick: 'clear' });
  if (sharedChoice(answer)) rows.push({ label: NO_TICK + 'Share with Team\u2026', description: 'Write this choice as a rule in .troth/scope.toml', pick: 'share' });
  rows.push({ label: NO_TICK + 'Other Database\u2026', description: 'Choose and approve one in Troth', pick: 'other' });
  if (paths.some((p) => !p.applies)) rows.push(DIALECT_ROW);
  if (withActions) rows.push({ label: NO_TICK + 'More Actions\u2026', description: '', pick: 'actions' });
  return rows;
}

const DIALECT_ROW: Row = { label: NO_TICK + 'SQL Dialect Only\u2026', description: 'Colours and keywords without a database', pick: 'dialect' };

/** The rows for paths of a folder that is not approved, or while Troth is not running. */
export function rowsWithoutDatabase(): Row[] {
  return [{ label: NO_TICK + 'Connect a Database in Troth\u2026', description: 'Choose and approve one in Troth', pick: 'other' }, DIALECT_ROW];
}

/** The database that "Share with Team" writes a rule for: the own choice of the only path. */
export function sharedChoice(answer: ChoicesResult): ChoiceView | undefined {
  const own = answer.paths.length === 1 ? answer.paths[0]?.own : undefined;
  return own === undefined ? undefined : answer.choices.find((c) => c.id === own);
}

/** What applies once the paths have no choice of their own. */
function afterClearing(chosen: PathView[]): string {
  const [first, ...others] = chosen;
  if (!first || others.some((p) => p.without !== first.without)) return '';
  return first.without ? `then ${first.without}, from ${first.withoutFrom ?? ''}` : 'then no names';
}

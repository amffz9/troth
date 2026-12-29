// "SQL dialect only": how Troth reads the SQL of a file or folder that has no
// database. The user's choice is kept by VS Code, outside the folder, so a
// repository can neither bring one nor change it.
// Plain types only: nothing here imports vscode, so the unit tests can use it.

export interface DialectChoice {
  uri: string;
  dialect: string;
}

/** The dialects by the names Troth knows them by (internal/editor/lsp/dialect.go). */
export const DIALECTS: Record<string, string> = {
  sqlserver: 'SQL Server',
  postgres: 'PostgreSQL',
  mysql: 'MySQL and MariaDB',
  sqlite: 'SQLite',
};

/** The choices once these files and folders have the dialect, or with '' none of their own. */
export function withDialect(choices: DialectChoice[], uris: string[], dialect: string): DialectChoice[] {
  const others = choices.filter((c) => !uris.includes(c.uri));
  return dialect === '' ? others : [...others, ...uris.map((uri) => ({ uri, dialect }))];
}

/** The dialect all of these have as their own choice; '' for none, undefined when they differ. */
export function ownDialect(choices: DialectChoice[], uris: string[]): string | undefined {
  const own = uris.map((uri) => choices.find((c) => c.uri === uri)?.dialect ?? '');
  return own.every((dialect) => dialect === own[0]) ? own[0] : undefined;
}

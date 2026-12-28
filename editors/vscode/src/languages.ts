// The languages Troth reads (internal/editor/hostsql/language.go), by VS Code's
// names for them. Nothing here imports vscode, so the unit tests can use it.
import type { State } from './protocol.ts';

/** Languages whose strings may hold SQL, beside PHP. */
export const CODE_LANGUAGES = ['java', 'kotlin', 'csharp', 'javascript', 'javascriptreact', 'typescript', 'typescriptreact', 'python', 'go'] as const;

export const LANGUAGES: readonly string[] = ['sql', 'php', ...CODE_LANGUAGES];

export const isCode = (language: string): boolean => (CODE_LANGUAGES as readonly string[]).includes(language);

/** The setting that says whether Troth suggests by itself in this language. */
export function suggestionSetting(language: string): string {
  if (isCode(language)) return 'suggestions.code';
  return language === 'php' ? 'suggestions.php' : 'suggestions.sql';
}

const NOTHING_SET_UP: readonly State[] = ['unbound', 'no-target', 'not-running', 'unsupported', 'no-root', 'unmapped'];

/**
 * Whether the status bar stays empty: most program files have no SQL, so one
 * in a folder that is not connected says nothing about it.
 */
export const isQuiet = (language: string, state: State): boolean => isCode(language) && NOTHING_SET_UP.includes(state);

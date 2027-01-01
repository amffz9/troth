// The lists that the extension opens for a choice go through here, so that
// the integration test can wait for one instead of guessing how long it takes.
import * as vscode from 'vscode';

let shown = 0;

/** How many lists were opened so far. */
export const listsShown = (): number => shown;

/** Opens a list to choose one row from. */
export function showList<T extends vscode.QuickPickItem>(items: readonly T[], options?: vscode.QuickPickOptions): Thenable<T | undefined> {
  shown++;
  return vscode.window.showQuickPick(items, options);
}

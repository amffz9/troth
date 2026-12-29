// "Share with Team…": writes the user's own choice for a file or folder as a
// rule in .troth/scope.toml, which the team shares. Troth works out the new
// text; it is shown as a difference first, and written only when the user
// agrees and the file is still the one it was made from.
import * as vscode from 'vscode';
import type { LanguageClient } from 'vscode-languageclient/node';
import type { PathParam, ShareRuleResult } from './protocol.ts';

/** Holds the proposed rule file for the right side of the difference. */
export const PROPOSAL_SCHEME = 'troth-proposal';
const PROPOSAL = vscode.Uri.from({ scheme: PROPOSAL_SCHEME, path: '/.troth/scope.toml' });
const ADD = 'Add Rule';

export class RuleSharing implements vscode.TextDocumentContentProvider {
  private proposal = '';
  private readonly changed = new vscode.EventEmitter<vscode.Uri>();
  readonly onDidChange = this.changed.event;

  provideTextDocumentContent(): string {
    return this.proposal;
  }

  /** Shows the rule that gives path the alias, and adds it when the user agrees. aliases are those its database has already. */
  async share(client: LanguageClient, folder: vscode.WorkspaceFolder, path: PathParam, aliases: string[], database: string): Promise<void> {
    const alias = await askAlias(aliases, database);
    if (!alias) return;
    const file = vscode.Uri.joinPath(folder.uri, '.troth', 'scope.toml');
    if (vscode.workspace.textDocuments.some((d) => d.isDirty && d.uri.toString() === file.toString())) {
      return void vscode.window.showWarningMessage('Save .troth/scope.toml first, then share the rule.');
    }
    const before = await readText(file);
    this.proposal = (await client.sendRequest<ShareRuleResult>('troth/shareRule', { path, alias, text: before })).text;
    this.changed.fire(PROPOSAL);
    const left = before === null ? vscode.Uri.from({ scheme: 'untitled', path: 'No rule file yet' }) : file;
    await vscode.commands.executeCommand('vscode.diff', left, PROPOSAL, '.troth/scope.toml: the new rule');
    const said = await vscode.window.showInformationMessage('Add this rule for everyone who works on this project? You then review it in Troth, as every change of the rules.', ADD);
    await closeProposal();
    if (said !== ADD) return;
    if ((await readText(file)) !== before) return void vscode.window.showWarningMessage('.troth/scope.toml changed meanwhile, so nothing was written. Share the rule again.');
    await vscode.workspace.fs.writeFile(file, new TextEncoder().encode(this.proposal));
    await vscode.window.showTextDocument(file);
  }
}

/** The alias to write: the database's own, one of several, or a new one. */
async function askAlias(aliases: string[], database: string): Promise<string | undefined> {
  if (aliases.length === 1) return aliases[0];
  if (aliases.length > 1) return vscode.window.showQuickPick(aliases, { title: 'Share with Team', placeHolder: 'The alias to write in the rule' });
  return vscode.window.showInputBox({
    title: 'Share with Team',
    prompt: 'A name for this database in the rules. Everyone gives it a database of their own in Troth.',
    value: database.toLowerCase().replace(/[^a-z0-9_.-]+/g, '-'),
    validateInput: (text) => (/^[A-Za-z0-9_.-]+$/.test(text) ? undefined : 'Use letters, digits, - _ and . only.'),
  });
}

/** The saved file as it is, with its byte order mark; null when there is none. Text that is not UTF-8 is an error. */
async function readText(file: vscode.Uri): Promise<string | null> {
  let bytes: Uint8Array;
  try {
    bytes = await vscode.workspace.fs.readFile(file);
  } catch (e) {
    if (e instanceof vscode.FileSystemError && e.code === 'FileNotFound') return null;
    throw e;
  }
  return new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(bytes);
}

async function closeProposal(): Promise<void> {
  const isProposal = (tab: vscode.Tab) => tab.input instanceof vscode.TabInputTextDiff && tab.input.modified.scheme === PROPOSAL_SCHEME;
  await vscode.window.tabGroups.close(vscode.window.tabGroups.all.flatMap((group) => group.tabs).filter(isProposal));
}

// "Write * out as column names": the lightbulb and Ctrl+. on a * that stands
// for columns, and the command in the palette. Troth says where that can be
// done and with which text (internal/editor/lsp/codeaction.go).
import * as vscode from 'vscode';
import { State as ClientState, type LanguageClient } from 'vscode-languageclient/node';
import { ERROR_UNKNOWN_METHOD, type CodeActionAnswer } from './protocol.ts';

/** What the chosen action runs; not in the command palette. */
const APPLY = 'troth.applyWrittenStar';

/** For a request of a command; the client would send `undefined` in its place as a parameter. */
const NEVER_CANCELLED = new vscode.CancellationTokenSource().token;

/** The change that writes one * out, for one version of its document. */
interface WrittenStar {
  title: string;
  document: vscode.TextDocument;
  version: number;
  edits: vscode.TextEdit[];
}

export class StarWriter {
  private readonly client: () => LanguageClient | undefined;
  /** Says why Troth gives a file no names, as a sentence; '' when it does. */
  private readonly whyNoNames: () => string;

  constructor(client: () => LanguageClient | undefined, whyNoNames: () => string) {
    this.client = client;
    this.whyNoNames = whyNoNames;
  }

  register(): vscode.Disposable {
    return vscode.commands.registerCommand(APPLY, (star: WrittenStar) => this.apply(star));
  }

  /**
   * The actions for a place, for the language client to hand to VS Code. They
   * run a command and hold no edit, because VS Code would apply an edit without
   * comparing versions. An answer that fails means no action: VS Code asks
   * with every move of the cursor, and an older Troth does not know the request.
   */
  async actionsAt(document: vscode.TextDocument, range: vscode.Range, only: vscode.CodeActionKind | undefined, token: vscode.CancellationToken): Promise<vscode.CodeAction[]> {
    let star: WrittenStar | undefined;
    try {
      star = await this.ask(document, range, only, token);
    } catch {
      return [];
    }
    if (!star) return [];
    const action = new vscode.CodeAction(star.title, vscode.CodeActionKind.RefactorRewrite);
    action.command = { command: APPLY, title: star.title, arguments: [star] };
    return [action];
  }

  /** The command: writes out the * at the cursor or in the selection, or else the first of the cursor's line. */
  async writeOut({ document, selection }: vscode.TextEditor): Promise<void> {
    const say = (why: string) => void vscode.window.showInformationMessage('No * was written out. ' + why);
    let star: WrittenStar | undefined;
    try {
      star = (await this.ask(document, selection)) ?? (await this.ask(document, document.lineAt(selection.active.line).range));
    } catch (e) {
      const { code, message } = e as { code?: number; message?: string };
      return say(code === ERROR_UNKNOWN_METHOD ? 'Update Troth: the one that is running does not know this yet.' : (message ?? 'Troth did not answer.'));
    }
    if (star) await this.apply(star);
    else say(this.whyNoNames() || 'Put the cursor at a * that stands for the columns of tables whose current columns Troth knows.');
  }

  private async ask(document: vscode.TextDocument, range: vscode.Range, only?: vscode.CodeActionKind, token: vscode.CancellationToken = NEVER_CANCELLED): Promise<WrittenStar | undefined> {
    const client = this.client();
    if (client?.state !== ClientState.Running) return undefined;
    const params = {
      textDocument: { uri: client.code2ProtocolConverter.asUri(document.uri) },
      range: client.code2ProtocolConverter.asRange(range),
      context: { diagnostics: [], only: only ? [only.value] : undefined },
    };
    const actions = await client.sendRequest<CodeActionAnswer[] | null>('textDocument/codeAction', params, token);
    const first = actions?.[0];
    const change = first?.edit.documentChanges[0];
    if (!first || !change) return undefined;
    const edits = change.edits.map((edit) => new vscode.TextEdit(client.protocol2CodeConverter.asRange(edit.range), edit.newText));
    return { title: first.title, document, version: change.textDocument.version, edits };
  }

  /** Puts the names in, if the text is still the one they were made for. */
  private async apply({ document, version, edits }: WrittenStar): Promise<void> {
    if (document.isClosed || document.version !== version) return void vscode.window.showInformationMessage('The text has changed since Troth was asked, so the * was left alone. Try again.');
    const change = new vscode.WorkspaceEdit();
    change.set(document.uri, edits);
    await vscode.workspace.applyEdit(change);
  }
}

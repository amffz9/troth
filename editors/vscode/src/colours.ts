// Colours SQL inside the strings of a program. VS Code shows the semantic
// colours of one extension per file, and in a program that place belongs to
// the language's own extension; so these are decorations, laid over its
// colours. SQL files and PHP get semantic tokens as usual.
import * as vscode from 'vscode';
import { State as ClientState, type LanguageClient } from 'vscode-languageclient/node';
import { isCode } from './languages.ts';
import { decodeTokens } from './tokens.ts';

/** Theme colours that stand out in light and dark themes. Text in quotes keeps the colour of the string. */
const THEME_COLOURS: Record<string, string> = {
  keyword: 'debugTokenExpression.name',
  number: 'debugTokenExpression.number',
  function: 'symbolIcon.functionForeground',
  type: 'symbolIcon.interfaceForeground',
  variable: 'symbolIcon.variableForeground',
  class: 'symbolIcon.classForeground', // a table the database has
  property: 'symbolIcon.fieldForeground', // a column of one
  comment: 'editorCodeLens.foreground',
};

const DELAY_MS = 150;

export class StringColours implements vscode.Disposable {
  private readonly styles = new Map<string, vscode.TextEditorDecorationType>();
  private readonly subs: vscode.Disposable[] = [];
  private readonly client: () => LanguageClient | undefined;
  private timer: NodeJS.Timeout | undefined;
  /** What is shown in each file, as "text:type", for the integration test. */
  readonly shown = new Map<string, string[]>();

  constructor(client: () => LanguageClient | undefined) {
    this.client = client;
    for (const [type, colour] of Object.entries(THEME_COLOURS)) {
      this.styles.set(type, vscode.window.createTextEditorDecorationType({ color: new vscode.ThemeColor(colour), rangeBehavior: vscode.DecorationRangeBehavior.ClosedClosed }));
    }
    this.subs.push(
      vscode.window.onDidChangeVisibleTextEditors(() => this.schedule()),
      vscode.workspace.onDidChangeTextDocument((e) => {
        if (isCode(e.document.languageId)) this.schedule();
      }),
      vscode.workspace.onDidChangeConfiguration((e) => {
        if (e.affectsConfiguration('troth.colours.code')) this.schedule();
      }),
    );
  }

  dispose(): void {
    if (this.timer) clearTimeout(this.timer);
    for (const s of [...this.subs, ...this.styles.values()]) s.dispose();
  }

  /** Colours the visible editors again, soon. */
  schedule(): void {
    if (this.timer) clearTimeout(this.timer);
    this.timer = setTimeout(() => {
      for (const editor of vscode.window.visibleTextEditors) if (isCode(editor.document.languageId) && editor.document.uri.scheme === 'file') void this.colour(editor);
    }, DELAY_MS);
  }

  private async colour(editor: vscode.TextEditor): Promise<void> {
    const client = this.client();
    const document = editor.document;
    const version = document.version;
    const isOn = vscode.workspace.getConfiguration('troth').inspect<boolean>('colours.code')?.globalValue ?? true;
    const ranges = new Map<string, vscode.Range[]>([...this.styles.keys()].map((type) => [type, []]));
    const shown: string[] = [];
    if (isOn && client?.state === ClientState.Running) {
      const types = client.initializeResult?.capabilities.semanticTokensProvider?.legend.tokenTypes ?? [];
      let data: number[];
      try {
        const params = { textDocument: { uri: client.code2ProtocolConverter.asUri(document.uri) } };
        data = (await client.sendRequest<{ data: number[] } | null>('textDocument/semanticTokens/full', params))?.data ?? [];
      } catch {
        return; // changed meanwhile, or no answer: what is shown stays until the next change
      }
      if (document.version !== version) return;
      for (const token of decodeTokens(data, types)) {
        const range = new vscode.Range(token.line, token.start, token.line, token.start + token.length);
        ranges.get(token.type)?.push(range);
        shown.push(document.getText(range) + ':' + token.type);
      }
    }
    for (const [type, style] of this.styles) editor.setDecorations(style, ranges.get(type) ?? []);
    this.shown.set(document.uri.toString(), shown);
  }
}

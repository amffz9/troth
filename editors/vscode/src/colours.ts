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
/** Right after Troth comes or goes, an answer can fail or be empty. It is then asked for again, this often at most. */
const RETRIES = 2;
const RETRY_MS = 1000;

export class StringColours implements vscode.Disposable {
  private readonly styles = new Map<string, vscode.TextEditorDecorationType>();
  private readonly subs: vscode.Disposable[] = [];
  private readonly client: () => LanguageClient | undefined;
  private timer: NodeJS.Timeout | undefined;
  private retryTimer: NodeJS.Timeout | undefined;
  /** How often each file was asked for again, at which version of its text. */
  private readonly retried = new Map<string, { version: number; count: number }>();
  /** What is shown in each file, as "text:type", for the integration test. */
  readonly shown = new Map<string, string[]>();
  /** How the last colouring of each file ended, in words, for the integration test to say when it waits in vain. */
  readonly ended = new Map<string, string>();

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
    clearTimeout(this.timer);
    clearTimeout(this.retryTimer);
    for (const s of [...this.subs, ...this.styles.values()]) s.dispose();
  }

  /** Colours the visible editors again, soon. */
  schedule(): void {
    clearTimeout(this.timer);
    clearTimeout(this.retryTimer);
    this.timer = setTimeout(() => this.colourVisible(), DELAY_MS);
  }

  private colourVisible(): void {
    for (const editor of vscode.window.visibleTextEditors) if (isCode(editor.document.languageId) && editor.document.uri.scheme === 'file') void this.colour(editor);
  }

  /** Asks again a little later for a file that got no colours, unless that was done often enough for this text. */
  private retry(key: string, version: number): void {
    const before = this.retried.get(key);
    const count = before?.version === version ? before.count : 0;
    if (count >= RETRIES) return;
    this.retried.set(key, { version, count: count + 1 });
    clearTimeout(this.retryTimer);
    this.retryTimer = setTimeout(() => this.colourVisible(), RETRY_MS);
  }

  private async colour(editor: vscode.TextEditor): Promise<void> {
    const client = this.client();
    const document = editor.document;
    const version = document.version;
    const isOn = vscode.workspace.getConfiguration('troth').inspect<boolean>('colours.code')?.globalValue ?? true;
    const ranges = new Map<string, vscode.Range[]>([...this.styles.keys()].map((type) => [type, []]));
    const shown: string[] = [];
    const key = document.uri.toString();
    this.ended.set(key, `asked at version ${version}, client ${client ? ClientState[client.state] : 'none'}, on ${isOn}`);
    if (isOn && client?.state === ClientState.Running) {
      const types = client.initializeResult?.capabilities.semanticTokensProvider?.legend.tokenTypes ?? [];
      let data: number[];
      try {
        const params = { textDocument: { uri: client.code2ProtocolConverter.asUri(document.uri) } };
        data = (await client.sendRequest<{ data: number[] } | null>('textDocument/semanticTokens/full', params))?.data ?? [];
      } catch (error) {
        this.ended.set(key, `no answer at version ${version}: ${String(error)}`);
        this.retry(key, version);
        return; // changed meanwhile, or no answer: what is shown stays
      }
      if (document.version !== version) {
        this.ended.set(key, `the text changed from version ${version} to ${document.version} meanwhile`);
        return;
      }
      this.ended.set(key, `${data.length / 5} tokens at version ${version}`);
      if (!data.length) this.retry(key, version);
      for (const token of decodeTokens(data, types)) {
        const range = new vscode.Range(token.line, token.start, token.line, token.start + token.length);
        ranges.get(token.type)?.push(range);
        shown.push(document.getText(range) + ':' + token.type);
      }
    }
    for (const [type, style] of this.styles) editor.setDecorations(style, ranges.get(type) ?? []);
    this.shown.set(key, shown);
  }
}

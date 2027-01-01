// The extension proper: starts `troth editor`, keeps rules and options sent,
// shows the status bar item and the actions. All rules live in Troth; this
// file only relays. It never logs document text and writes nothing into the
// workspace.

import { execFile, spawn } from 'node:child_process';
import * as fs from 'node:fs';
import * as vscode from 'vscode';
import { LanguageClient, State as ClientState } from 'vscode-languageclient/node';
import type { CompletionItem, CompletionList, ProvideCompletionItemsSignature } from 'vscode-languageclient/node';
import { bundledHelper, findExecutable, isWsl, proxyEnv, type Found } from './discovery.ts';
import {
  ERROR_CONTENT_MODIFIED,
  ERROR_INVALID_PARAMS,
  ERROR_NOT_RUNNING,
  ERROR_UNKNOWN_METHOD,
  type BindingResult,
  type Builder,
  type ChoicesResult,
  type Explain,
  type PathParam,
  type PreviewResult,
  type StartResult,
  type Status,
  type StatusChanged,
} from './protocol.ts';
import { appliesNow, menuRows, pathsTitle, rowsWithoutDatabase, sharedChoice, type Pick } from './choices.ts';
import { StringColours } from './colours.ts';
import { listsShown, showList } from './lists.ts';
import { DIALECTS, ownDialect, withDialect, type DialectChoice } from './dialects.ts';
import { folderRow } from './folders.ts';
import { LANGUAGES, isQuiet, suggestionSetting } from './languages.ts';
import { RulesSync } from './rules.ts';
import { PROPOSAL_SCHEME, RuleSharing } from './share.ts';
import { SideBar, type FolderItem, type SideBarContent } from './sidebar.ts';
import { StarWriter } from './star.ts';
import { advice, describe, describeLink, withDialectNamed, type Shown } from './status.ts';
import { TROTH_SCHEME, partsFromWire, wireUriFrom } from './uris.ts';

/** Where Troth is downloaded from. */
const RELEASES = 'https://github.com/amffz9/troth/releases';
const GET_TROTH = 'Get Troth';

/** How long Connect Folder waits for Troth to start, and how often it looks. */
const START_WAIT_MS = 30_000;
const START_POLL_MS = 500;

/** What a click on the status bar item runs; not in the command palette. */
const STATUS_CLICKED = 'troth.statusClicked';
const DIALECTS_KEY = 'troth.dialects';

/** How long the status bar says what was just chosen. */
const SAID_FOR_MS = 6000;

/** The files and folders a command is for: the selected ones, the clicked one or the open file. Says so when there are none on disk. */
function clickedOrOpen(clicked?: vscode.Uri, selected?: vscode.Uri[]): vscode.Uri[] {
  const uris = selected?.length ? selected : [clicked ?? vscode.window.activeTextEditor?.document.uri].filter((uri) => uri !== undefined);
  if (uris.length && uris.every((uri) => uri.scheme === 'file')) return uris;
  void vscode.window.showInformationMessage('Choose files or folders on disk, in the explorer or by opening one.');
  return [];
}
// The protocol takes file: URIs only (internal/editor/lsp/uri.go placeOf), so
// vscode-remote documents are not selected; WSL windows run this extension in
// the distribution, where documents are file: too.
export const SELECTOR = LANGUAGES.map((language) => ({ scheme: 'file', language }));

/** A folder or a file as a request names it. */
interface Asked {
  client: LanguageClient;
  name: string;
  uri: vscode.Uri;
  params: { rootUri: string } | { textDocument: { uri: string } };
}

/** Tells a row of the side bar from a file or folder of the explorer. */
const isRow = (clicked: vscode.Uri | FolderItem | undefined): clicked is FolderItem => clicked !== undefined && 'folder' in clicked;

type Off = 'untrusted' | 'remote' | 'no-folder' | 'no-exe' | undefined;

export class Troth implements vscode.Disposable {
  private client: LanguageClient | undefined;
  private starting: Promise<void> | undefined;
  private off: Off;
  private badSetting: string | undefined;
  /** Where this extension is installed; it carries troth-editor in bin/. */
  private extensionRoot = '';
  private state!: vscode.Memento;
  private readonly sharing = new RuleSharing();
  private found: Found | undefined;
  private linkState: 'running' | 'not-running' | 'restart-needed' = 'running';
  private linkMessage = '';
  private shown: Shown | undefined;
  private lastStatus: Status | undefined;
  private refreshTimer: NodeJS.Timeout | undefined;
  private colours: StringColours | undefined;
  private readonly sideBar = new SideBar(() => this.lookAtFolders());
  private readonly stars = new StarWriter(() => this.client, () => this.whyNoNames());
  private refreshSeq = 0;
  private readonly watchers = new Map<string, vscode.FileSystemWatcher>();
  private readonly subs: vscode.Disposable[] = [];
  private readonly item: vscode.StatusBarItem;
  private readonly out: vscode.OutputChannel;
  private readonly rules: RulesSync;

  /** Set only when VS Code runs the extension's own tests (see demo()). */
  private testMode = false;

  constructor() {
    this.out = vscode.window.createOutputChannel('Troth');
    this.item = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 0);
    this.item.name = 'Troth';
    this.item.command = STATUS_CLICKED;
    this.rules = new RulesSync({
      read: async (rootUri) => {
        try {
          return await vscode.workspace.fs.readFile(vscode.Uri.joinPath(vscode.Uri.parse(rootUri), '.troth', 'scope.toml'));
        } catch (e) {
          if (e instanceof vscode.FileSystemError && e.code === 'FileNotFound') return null;
          throw e;
        }
      },
      send: (rootUri, text) => {
        void this.client?.sendNotification('troth/rules', { rootUri, text });
      },
    });
  }

  // ---- lifecycle -------------------------------------------------------

  register(context: vscode.ExtensionContext): void {
    this.testMode = context.extensionMode === vscode.ExtensionMode.Test;
    this.extensionRoot = context.extensionPath;
    this.state = context.workspaceState;
    const reg = (id: string, fn: (...args: never[]) => unknown) => this.subs.push(vscode.commands.registerCommand(id, fn));
    reg('troth.showActions', () => this.showActions());
    reg(STATUS_CLICKED, () => this.statusClicked());
    reg('troth.chooseDatabase', (clicked?: vscode.Uri | FolderItem, selected?: vscode.Uri[]) => this.chooseDatabase(isRow(clicked) ? clicked.folder.uri : clicked, selected));
    reg('troth.chooseDialect', (clicked?: vscode.Uri, selected?: vscode.Uri[]) => this.chooseDialect(clicked, selected));
    reg('troth.explainTarget', (row?: FolderItem) => this.explainTarget(row?.folder));
    reg('troth.bindFolder', (row?: FolderItem) => this.bind('folder', row?.folder));
    reg('troth.bindFile', () => this.bind('file'));
    reg('troth.openObject', () => this.openObject());
    reg('troth.previewStatement', () => this.previewStatement());
    reg('troth.disconnectFolder', (row?: FolderItem) => this.disconnectFolder(row?.folder));
    reg('troth.completeHere', () => this.completeHere());
    reg('troth.writeStarOut', () => this.writeStarOut());
    reg('troth.startTroth', () => this.startTroth());
    reg('troth.openTroth', () => this.openTroth());
    reg('troth.restart', () => this.restart());

    this.subs.push(
      vscode.workspace.registerTextDocumentContentProvider(TROTH_SCHEME, { provideTextDocumentContent: (uri) => this.objectText(uri) }),
      vscode.workspace.registerTextDocumentContentProvider(PROPOSAL_SCHEME, this.sharing),
      vscode.window.onDidChangeActiveTextEditor(() => this.scheduleStatusBar()),
      vscode.workspace.onDidChangeConfiguration((e) => {
        if (e.affectsConfiguration('troth.path')) void this.restart();
        else if (e.affectsConfiguration('troth.builders')) void this.configure();
      }),
      vscode.workspace.onDidGrantWorkspaceTrust(() => void this.start()),
      vscode.workspace.onDidChangeWorkspaceFolders((e) => void this.foldersChanged(e)),
      this.stars.register(),
      this.sideBar,
      this.item,
      this.out,
    );
    this.colours = new StringColours(() => this.client);
    this.subs.push(this.colours);
    context.subscriptions.push(this);
    void this.start();
  }

  dispose(): void {
    if (this.refreshTimer) clearTimeout(this.refreshTimer);
    for (const w of this.watchers.values()) w.dispose();
    this.watchers.clear();
    for (const s of this.subs) s.dispose();
    void this.client?.stop().catch(() => undefined);
  }

  private settings(): vscode.WorkspaceConfiguration {
    return vscode.workspace.getConfiguration('troth');
  }

  /** Builders from the user's own settings; the workspace level is never read. */
  private builders(): Builder[] {
    const v = this.settings().inspect<unknown>('builders')?.globalValue;
    if (!Array.isArray(v)) return [];
    return v.filter(
      (b): b is Builder =>
        typeof b === 'object' && b !== null && typeof (b as Builder).method === 'string' && Number.isInteger((b as Builder).argument) && ['table', 'columns', 'condition', 'raw'].includes((b as Builder).kind),
    );
  }

  /** The dialects chosen for files and folders without a database; see dialects.ts. */
  private dialects(): DialectChoice[] {
    return this.state.get<DialectChoice[]>(DIALECTS_KEY, []);
  }

  /** What Troth is told at the start and by troth/configure. */
  private options(): { builders: Builder[]; dialects: DialectChoice[] } {
    return { builders: this.builders(), dialects: this.dialects() };
  }

  /**
   * Reach `troth --demo` instead of Troth. Only the extension's own tests can
   * ask for it, with TROTH_VSCODE_DEMO=1 in the test host's environment; it is
   * no setting, so no user or workspace can turn it on.
   */
  private demo(): boolean {
    return this.testMode && process.env['TROTH_VSCODE_DEMO'] === '1';
  }

  private suggestions(language: string): boolean {
    const v = this.settings().inspect<boolean>(suggestionSetting(language));
    return v?.globalValue ?? v?.defaultValue ?? true;
  }

  private async wslWindowsPaths(): Promise<{ wslWindowsLocalAppData?: string; wslWindowsProgramFiles?: string }> {
    const ask = (name: string) =>
      new Promise<string | undefined>((resolve) => {
        execFile('cmd.exe', ['/c', `echo %${name}%`], { cwd: '/mnt/c', timeout: 4000, windowsHide: true }, (err, stdout) => {
          const v = stdout?.toString().trim();
          if (err || !v || v.includes('%')) return resolve(undefined);
          execFile('wslpath', ['-u', v], { timeout: 4000 }, (e2, out2) => resolve(e2 ? undefined : out2.toString().trim() || undefined));
        });
      });
    return { wslWindowsLocalAppData: await ask('LOCALAPPDATA'), wslWindowsProgramFiles: await ask('ProgramFiles') };
  }

  start(): Promise<void> {
    this.starting ??= this.doStart().finally(() => {
      this.starting = undefined;
    });
    return this.starting;
  }

  private async doStart(): Promise<void> {
    if (this.client) return;
    this.off = undefined;
    this.found = undefined;
    this.badSetting = undefined;
    if (!vscode.workspace.isTrusted) {
      this.off = 'untrusted';
    } else if (vscode.env.remoteName !== undefined && vscode.env.remoteName !== 'wsl') {
      this.off = 'remote';
    } else if (!vscode.workspace.workspaceFolders?.length) {
      this.off = 'no-folder';
    }
    if (this.off) return this.showWhyOff();

    const env = { platform: process.platform, env: process.env as Record<string, string | undefined> };
    const userSet = !!this.settings().inspect<string>('path')?.globalValue;
    const extra = isWsl(env) && !userSet ? await this.wslWindowsPaths() : undefined;
    const bundled = bundledHelper(this.extensionRoot, process.platform, process.arch);
    const result = findExecutable(this.settings(), env, { exists: (f) => fs.existsSync(f) }, extra, bundled);
    if (!result.path) {
      this.off = 'no-exe';
      this.badSetting = 'badSetting' in result ? result.badSetting : undefined;
      return this.showWhyOff();
    }
    this.found = result;
    // A package made on Windows does not mark the program as one that can be run.
    if (result.source === 'bundled' && process.platform !== 'win32') {
      try {
        fs.chmodSync(result.path, 0o755);
      } catch {
        // Starting it says so if it cannot be run.
      }
    }

    const args = result.helper ? [] : ['editor'];
    if (this.demo()) args.push('--demo');
    const folders = vscode.workspace.workspaceFolders ?? [];
    const client = new LanguageClient(
      'troth',
      'Troth',
      {
        command: result.path,
        args,
        // In WSL the proxy reads the distribution from its working folder too.
        options: { env: proxyEnv(env), cwd: isWsl(env) ? folders[0]?.uri.fsPath : undefined },
      },
      {
        documentSelector: SELECTOR,
        initializationOptions: this.options(),
        outputChannel: this.out,
        uriConverters: {
          code2Protocol: (uri) => (uri.scheme === TROTH_SCHEME ? (wireUriFrom(uri) ?? uri.toString()) : uri.toString()),
          protocol2Code: (value) => {
            const p = partsFromWire(value);
            return p ? vscode.Uri.from(p) : vscode.Uri.parse(value);
          },
        },
        middleware: {
          provideCompletionItem: (document, position, context, token, next) => this.provideCompletion(document, position, context, token, next),
          provideCodeActions: (document, range, context, token) => this.stars.actionsAt(document, range, context.only, token),
        },
      },
    );
    client.onNotification('troth/statusChanged', (p: StatusChanged) => this.statusChanged(p));
    client.onDidChangeState((e) => {
      if (e.newState === ClientState.Running) {
        this.rules.reset();
        void this.syncRules(true).then(() => this.scheduleRefresh());
        this.colours?.schedule();
      } else {
        this.scheduleRefresh();
      }
    });
    this.client = client;
    try {
      await client.start();
    } catch {
      this.out.appendLine('Troth: the language server could not be started.');
      this.client = undefined;
      this.off = 'no-exe';
      this.badSetting = result.path;
      return this.showWhyOff();
    }
    this.watchFolders();
    this.scheduleRefresh();
  }

  private showWhyOff(): Promise<void> {
    this.sideBar.schedule();
    return this.refresh();
  }

  async restart(): Promise<void> {
    const old = this.client;
    this.client = undefined;
    this.linkState = 'running';
    for (const w of this.watchers.values()) w.dispose();
    this.watchers.clear();
    try {
      await old?.stop();
    } catch {
      /* already stopped */
    }
    this.rules.reset();
    await this.start();
  }

  private async foldersChanged(e: vscode.WorkspaceFoldersChangeEvent): Promise<void> {
    if (!this.client) {
      await this.start();
      return;
    }
    for (const f of e.removed) {
      this.watchers.get(f.uri.toString())?.dispose();
      this.watchers.delete(f.uri.toString());
      this.rules.forget(this.rootUri(f));
    }
    this.watchFolders();
    for (const f of e.added) await this.rules.sync(this.rootUri(f), true);
    this.scheduleRefresh();
  }

  private rootUri(f: vscode.WorkspaceFolder): string {
    return this.client ? this.client.code2ProtocolConverter.asUri(f.uri) : f.uri.toString();
  }

  private watchFolders(): void {
    for (const f of vscode.workspace.workspaceFolders ?? []) {
      const key = f.uri.toString();
      if (this.watchers.has(key)) continue;
      // The folder too: when it is deleted, VS Code says so of the folder only.
      const w = vscode.workspace.createFileSystemWatcher(new vscode.RelativePattern(f, '{.troth,.troth/scope.toml}'));
      const again = () => void this.rules.sync(this.rootUri(f)).then(() => this.scheduleRefresh());
      w.onDidChange(again);
      w.onDidCreate(again);
      w.onDidDelete(again);
      this.watchers.set(key, w);
    }
  }

  private async syncRules(force: boolean): Promise<void> {
    const roots = (vscode.workspace.workspaceFolders ?? []).map((f) => this.rootUri(f));
    await this.rules.syncAll(roots, force);
  }

  private async configure(): Promise<void> {
    if (!this.client || this.client.state !== ClientState.Running) return;
    try {
      await this.client.sendRequest('troth/configure', this.options());
    } catch {
      this.out.appendLine('Troth: the settings could not be sent.');
    }
  }

  // ---- completion ------------------------------------------------------

  private async provideCompletion(
    document: vscode.TextDocument,
    position: vscode.Position,
    context: vscode.CompletionContext,
    token: vscode.CancellationToken,
    next: ProvideCompletionItemsSignature,
  ): Promise<vscode.CompletionItem[] | vscode.CompletionList | null | undefined> {
    if (!this.suggestions(document.languageId)) return undefined; // then only "Troth: Complete here" asks
    return next(document, position, context, token);
  }

  /** Asks Troth alone for names at the cursor and offers them in a Quick Pick. */
  async completeHere(): Promise<void> {
    const editor = vscode.window.activeTextEditor;
    if (!editor || !this.applicable(editor.document)) return void vscode.window.showInformationMessage('Open a file on disk with SQL in it to ask Troth for names.');
    const client = this.client;
    if (!client || client.state !== ClientState.Running) return this.notReady();
    const doc = editor.document;
    const asked = doc.version; // the names, and the places they go to, are for this text
    const pos = editor.selection.active;
    let result: CompletionList | CompletionItem[] | null;
    try {
      const params = {
        textDocument: { uri: client.code2ProtocolConverter.asUri(doc.uri) },
        position: client.code2ProtocolConverter.asPosition(pos),
        context: { triggerKind: 1 },
      };
      result = await client.sendRequest<CompletionList | CompletionItem[] | null>('textDocument/completion', params);
    } catch (e) {
      return void this.showError(e);
    }
    const items: CompletionItem[] = Array.isArray(result) ? result : (result?.items ?? []);
    if (items.length === 0) {
      return void vscode.window.showInformationMessage(('Troth has no names here. ' + this.whyNoNames()).trim());
    }
    const picked = await showList(
      items.map((it) => ({ label: it.label, description: it.detail ?? '', item: it })),
      { placeHolder: 'Names from Troth', matchOnDescription: true },
    );
    if (!picked) return;
    if (doc.isClosed || doc.version !== asked) return void vscode.window.showInformationMessage('The text has changed since Troth was asked, so nothing was put in. Choose Complete here again.');
    const it = picked.item;
    const conv = client.protocol2CodeConverter;
    const te = it.textEdit;
    let range: vscode.Range;
    let text: string;
    if (te && 'range' in te) {
      range = conv.asRange(te.range);
      text = te.newText;
    } else if (te && 'replace' in te) {
      range = conv.asRange(te.replace);
      text = te.newText;
    } else {
      range = doc.getWordRangeAtPosition(pos) ?? new vscode.Range(pos, pos);
      text = it.insertText ?? it.label;
    }
    const edit = new vscode.WorkspaceEdit();
    edit.replace(doc.uri, range, text);
    for (const extra of it.additionalTextEdits ?? []) edit.replace(doc.uri, conv.asRange(extra.range), extra.newText);
    await vscode.workspace.applyEdit(edit);
  }

  private async writeStarOut(): Promise<void> {
    const cur = this.current();
    if (cur) await this.stars.writeOut(cur.editor);
  }

  /** What stands between the open file and names from its database, as a sentence; '' when nothing does. */
  private whyNoNames(): string {
    return this.lastStatus ? advice(this.lastStatus.state, this.lastStatus.action, this.lastStatus.reason) : '';
  }

  // ---- status ----------------------------------------------------------

  private applicable(doc: vscode.TextDocument | undefined): doc is vscode.TextDocument {
    return !!doc && doc.uri.scheme === 'file' && LANGUAGES.includes(doc.languageId);
  }

  private statusChanged(p: StatusChanged): void {
    this.colours?.schedule(); // the names it knows may have changed
    if (p.state) {
      this.linkState = p.state;
      this.linkMessage = p.message ?? '';
      // Only the proxy of Troth 0.5.1 or older says this: a newer one offers everything from the start.
      if (p.state === 'restart-needed') {
        void vscode.window.showInformationMessage('Troth is running now. Restart the language server to get names.', 'Restart').then((c) => c && this.restart());
      }
    }
    this.scheduleRefresh();
  }

  /** Asks again for what the status bar and the side bar show, soon. */
  scheduleRefresh(): void {
    this.sideBar.schedule();
    this.scheduleStatusBar();
  }

  private scheduleStatusBar(): void {
    if (this.refreshTimer) clearTimeout(this.refreshTimer);
    this.refreshTimer = setTimeout(() => void this.refresh(), 80);
  }

  async statusOf(uri: vscode.Uri): Promise<Status | undefined> {
    return this.askStatus((client) => ({ textDocument: { uri: client.code2ProtocolConverter.asUri(uri) } }));
  }

  private async askStatus(of: (client: LanguageClient) => { textDocument: { uri: string } } | { rootUri: string }): Promise<Status | undefined> {
    const client = this.client;
    if (!client || client.state !== ClientState.Running) return undefined;
    const params = of(client);
    for (let attempt = 0; attempt < 2; attempt++) {
      try {
        return await client.sendRequest<Status>('troth/status', params);
      } catch (e) {
        const code = (e as { code?: number }).code;
        if (code === ERROR_CONTENT_MODIFIED) continue;
        if (code === ERROR_NOT_RUNNING) return { state: 'not-running', reason: '', action: 'start-troth' };
        return undefined;
      }
    }
    return undefined;
  }

  /** What the side bar shows: the state of each folder, or why there is none to show. */
  private async lookAtFolders(): Promise<SideBarContent> {
    const nothing = (state: SideBarContent['state']): SideBarContent => ({ state, items: [] });
    if (!vscode.workspace.workspaceFolders?.length) return nothing('no-folder');
    if (this.off === 'no-exe') return nothing('not-found');
    if (this.off === 'remote') return nothing('remote');
    if (this.client?.state !== ClientState.Running) return nothing('starting');
    const items: FolderItem[] = [];
    // One after the other: Troth answers a few requests of an editor at a time.
    for (const folder of vscode.workspace.workspaceFolders ?? []) {
      const status = await this.askStatus(() => ({ rootUri: this.rootUri(folder) }));
      if (status?.state === 'not-running') return nothing('not-running');
      items.push({ folder, row: folderRow(status) });
    }
    return { state: 'folders', items };
  }

  private async refresh(): Promise<void> {
    const seq = ++this.refreshSeq;
    const doc = vscode.window.activeTextEditor?.document;
    if (!this.applicable(doc) || this.off === 'untrusted' || this.off === 'no-folder') return this.show(undefined);
    if (this.off === 'remote') return this.show({ text: 'Troth \u00b7 Not available in this remote window', tooltip: 'Troth reaches the desktop app on this PC, from a local or WSL window only.', severity: 'normal', action: 'none' });
    if (this.off === 'no-exe') {
      const tip = this.badSetting ? `troth.path names a program that is not there: ${this.badSetting}` : 'Troth was not found. Install it, or set troth.path in your user settings.';
      return this.show({ text: 'Troth \u00b7 Not found', tooltip: tip, severity: 'warning', action: 'none' });
    }
    if (!this.client || this.client.state !== ClientState.Running) return this.show({ text: 'Troth \u00b7 Starting', tooltip: '', severity: 'normal', action: 'none' });
    const status = await this.statusOf(doc.uri);
    if (seq !== this.refreshSeq) return;
    this.lastStatus = status;
    if (!status) return this.show({ text: 'Troth \u00b7 No answer', tooltip: 'Troth did not answer; it will be asked again on the next change.', severity: 'warning', action: 'none' });
    if (status.action === 'send-rules') void this.syncRules(true);
    if (isQuiet(doc.languageId, status.state)) return this.show(undefined);
    const link = this.linkState !== 'running' ? describeLink(this.linkState, this.linkMessage) : undefined;
    const shown = link && (status.state === 'not-running' || this.linkState === 'restart-needed') ? link : describe(status);
    this.show(withDialectNamed(shown, status.dialect));
  }

  private show(s: Shown | undefined): void {
    this.shown = s;
    if (!s) return this.item.hide();
    this.item.text = s.text;
    this.item.tooltip = s.tooltip;
    this.item.backgroundColor = s.severity === 'error' ? new vscode.ThemeColor('statusBarItem.errorBackground') : s.severity === 'warning' ? new vscode.ThemeColor('statusBarItem.warningBackground') : undefined;
    this.item.show();
  }

  /** For the integration test: read-only views of what the extension holds. */
  api() {
    return {
      statusText: () => (this.shown ? this.shown.text : ''),
      sideBar: () => this.sideBar.shown,
      clientState: () => (this.client ? ClientState[this.client.state] : 'none'),
      off: () => this.off ?? '',
      program: () => this.found?.source ?? '',
      stringColours: (uri: vscode.Uri) => this.colours?.shown.get(uri.toString()) ?? [],
      colouringEnded: (uri: vscode.Uri) => this.colours?.ended.get(uri.toString()) ?? 'never asked',
      listsShown,
      status: async (uri: vscode.Uri) => this.statusOf((await vscode.workspace.openTextDocument(uri)).uri),
      refresh: () => this.refresh(),
      request: (method: string, params: unknown): Promise<unknown> => (this.client ? this.client.sendRequest(method, params) : Promise.reject(new Error('not started'))),
      uriOf: (uri: vscode.Uri): string => (this.client ? this.client.code2ProtocolConverter.asUri(uri) : uri.toString()),
    };
  }

  // ---- actions ---------------------------------------------------------

  private notReady(): void {
    const why =
      this.off === 'no-exe'
        ? this.badSetting
          ? `troth.path names a program that is not there: ${this.badSetting}`
          : 'Troth was not found. Install it or set troth.path in your user settings.'
        : this.off === 'untrusted'
          ? 'This workspace is not trusted, so Troth is off.'
          : this.off === 'remote'
            ? 'Troth works in local and WSL windows only.'
            : 'Troth is not started.';
    void vscode.window.showWarningMessage(why, ...(this.off === 'no-exe' ? [GET_TROTH, 'Open settings'] : [])).then((chosen) => {
      if (chosen === GET_TROTH) this.getTroth();
      else if (chosen) void vscode.commands.executeCommand('workbench.action.openSettings', 'troth.path');
    });
  }

  /** Opens the page Troth is downloaded from. Nothing is installed from here. */
  private getTroth(): void {
    void vscode.env.openExternal(vscode.Uri.parse(RELEASES));
  }

  private showError(e: unknown): void {
    void vscode.window.showErrorMessage((e as { message?: string }).message ?? 'Troth could not do that.');
  }

  private current(): { client: LanguageClient; editor: vscode.TextEditor } | undefined {
    const editor = vscode.window.activeTextEditor;
    if (!editor || !this.applicable(editor.document)) {
      void vscode.window.showInformationMessage('Open a file on disk with SQL in it first.');
      return undefined;
    }
    if (!this.client || this.client.state !== ClientState.Running) {
      this.notReady();
      return undefined;
    }
    return { client: this.client, editor };
  }

  /** Opens the databases to choose from where names are given, else what can be done about it. */
  private async statusClicked(): Promise<void> {
    const doc = vscode.window.activeTextEditor?.document;
    if (doc && this.lastStatus?.state === 'bound') await this.chooseDatabase(doc.uri, undefined, 'with actions');
    else await this.showActions();
  }

  private async showActions(): Promise<void> {
    const cur = vscode.window.activeTextEditor;
    if (!cur || !this.applicable(cur.document)) return;
    if (!this.client || this.client.state !== ClientState.Running) return this.notReady();
    const status = await this.statusOf(cur.document.uri);
    const file = vscode.workspace.asRelativePath(cur.document.uri, false).split('/').pop();
    type Item = vscode.QuickPickItem & { run?: () => unknown };
    const items: Item[] = [];
    const action = status?.action ?? 'none';
    if (action === 'start-troth') items.push({ label: 'Start Troth', description: 'Troth is not running', run: () => this.startTroth() });
    if (action === 'fix-rules') items.push({ label: 'Open the rule file', description: status?.reason ?? '', run: () => this.openRuleFile(cur.document.uri) });
    if (status && ['connect-workspace', 'wait', 'review-in-troth', 'bind-alias-in-troth', 'open-troth'].includes(action)) {
      const text = advice(status.state, status.action, status.reason);
      items.push({ label: text, run: () => void vscode.window.showInformationMessage(text) });
    }
    items.push(
      { label: 'Choose Database\u2026', description: `For ${file}`, run: () => this.chooseDatabase(cur.document.uri) },
      { label: 'SQL Dialect\u2026', description: 'For SQL without a database', run: () => this.chooseDialect(cur.document.uri) },
      { label: `Explain target for ${file}`, run: () => this.explainTarget() },
      { label: 'Connect Folder…', description: 'Choose its database in Troth and approve', run: () => this.bind('folder') },
      { label: 'Open object in Troth', description: 'The name at the cursor', run: () => this.openObject() },
      { label: 'Preview statement in Troth', description: 'No execution', run: () => this.previewStatement() },
      { label: 'Disconnect this folder', run: () => this.disconnectFolder() },
    );
    const picked = await showList(items, { placeHolder: this.shown?.text ?? 'Troth' });
    await picked?.run?.();
  }

  private async openRuleFile(from: vscode.Uri): Promise<void> {
    const folder = vscode.workspace.getWorkspaceFolder(from);
    if (!folder) return;
    try {
      await vscode.window.showTextDocument(vscode.Uri.joinPath(folder.uri, '.troth', 'scope.toml'));
    } catch {
      void vscode.window.showWarningMessage('The rule file could not be opened.');
    }
  }

  /**
   * Starts the Troth program. The proxy does it: it knows where Troth ran
   * from last, which this extension does not. A proxy of an older Troth does
   * not know the request, and that Troth is then started as the program
   * the proxy is.
   */
  async startTroth(): Promise<boolean> {
    if (!this.found) {
      this.notReady();
      return false;
    }
    try {
      const answer = await this.client?.sendRequest<StartResult>('troth/startProgram', {});
      if (answer?.started) return true;
      if (answer?.reason) {
        void vscode.window.showWarningMessage(answer.reason, ...(answer.notInstalled ? [GET_TROTH] : [])).then((chosen) => chosen && this.getTroth());
        return false;
      }
    } catch {
      // An older proxy: start it below.
    }
    if (this.found.helper) {
      void vscode.window.showWarningMessage('Troth could not be started.');
      return false;
    }
    try {
      const child = spawn(this.found.path, this.demo() ? ['--demo'] : [], { detached: true, stdio: 'ignore' });
      child.on('error', () => undefined);
      child.unref();
      return true;
    } catch {
      void vscode.window.showWarningMessage('Troth could not be started.');
      return false;
    }
  }

  /**
   * Makes sure Troth runs before something is asked of it: starts it if it
   * does not, and waits until the proxy has reached it. Says so when it
   * does not come in time.
   */
  private async trothRunning(uri: vscode.Uri): Promise<boolean> {
    const away = async () => (await this.statusOf(uri))?.state === 'not-running';
    if (!(await away())) return true;
    if (!(await this.startTroth())) return false;
    return vscode.window.withProgress({ location: vscode.ProgressLocation.Notification, title: 'Starting Troth…' }, async () => {
      for (let waited = 0; waited < START_WAIT_MS; waited += START_POLL_MS) {
        await new Promise((resolve) => setTimeout(resolve, START_POLL_MS));
        if (!(await away())) return true;
      }
      void vscode.window.showWarningMessage('Troth did not start in time. Start it, then try again.');
      return false;
    });
  }

  /** Brings Troth's window forward, at its settings for editors. Starts Troth first if it does not run. */
  async openTroth(): Promise<void> {
    const open = vscode.window.activeTextEditor?.document.uri;
    const folder = (open && vscode.workspace.getWorkspaceFolder(open)) ?? vscode.workspace.workspaceFolders?.[0];
    const client = this.client;
    if (!folder || client?.state !== ClientState.Running) return this.notReady();
    const wasAway = (await this.statusOf(folder.uri))?.state === 'not-running';
    if (!(await this.trothRunning(folder.uri))) return;
    try {
      const { delivered } = await client.sendRequest<{ delivered: boolean }>('troth/openInTroth', { rootUri: this.rootUri(folder) });
      if (!delivered && !wasAway) this.sayNoWindow();
    } catch (e) {
      if ((e as { code?: number }).code === ERROR_INVALID_PARAMS) return void vscode.window.showInformationMessage('Update Troth to open it from here: the one that is running does not know this yet.');
      this.showError(e);
    }
  }

  private sayNoWindow(): void {
    void vscode.window.showInformationMessage("Troth's window is not open. Start Troth and try again.", 'Start Troth').then((c) => c && this.startTroth());
  }

  /** Writes to the output channel where the database of a folder, or else of the open file, comes from. */
  async explainTarget(folder?: vscode.WorkspaceFolder): Promise<void> {
    const asked = this.folderOrFile(folder);
    if (!asked) return;
    let res: Explain;
    try {
      res = await asked.client.sendRequest<Explain>('troth/explainTarget', asked.params);
    } catch (e) {
      return this.showError(e);
    }
    const o = this.out;
    o.appendLine('');
    o.appendLine(`Explain target for ${asked.name}`);
    o.appendLine(`  State: ${res.state}. ${res.reason}`);
    if (res.rootLabel) o.appendLine(`  Folder: ${res.rootLabel}`);
    if (res.target) o.appendLine(`  Target: ${res.target.connection ?? ''} / ${res.target.databaseName ?? ''}${res.target.readOnly ? ' (read-only)' : ''}`);
    if (res.dialect) o.appendLine(`  SQL dialect: ${res.dialect.name}, chosen for ${res.dialect.from}`);
    if (res.state === 'not-running') o.appendLine('  Colours, keywords and functions work without Troth. Start it to see the database, the rules that match and the names.');
    if (res.catalog) o.appendLine(`  Catalog: ${res.catalog.freshness}${res.catalog.notes.length ? ' - ' + res.catalog.notes.join(' ') : ''}`);
    for (const c of res.candidates) {
      const where = [c.source, c.pattern, c.line ? `line ${c.line}` : ''].filter(Boolean).join(', ');
      const to = c.target ? ` -> ${c.target.connection ?? ''} / ${c.target.databaseName ?? ''}` : '';
      o.appendLine(`  ${c.won ? '*' : '-'} ${c.alias ?? 'folder default'} (${where})${to}: ${c.reason}`);
    }
    if (res.rules) {
      o.appendLine(`  Rule file: ${res.rules.missing ? 'none' : res.rules.reviewed ? 'reviewed' : 'not reviewed'}${res.rules.problem ? '. ' + res.rules.problem : ''}`);
      if (res.rules.paths.length || res.rules.aliases.length) o.appendLine(`  Changed: ${[...res.rules.paths, ...res.rules.aliases].join(', ')}`);
    }
    o.show(true);
  }

  /** What an action is asked for: the folder of a row in the side bar, or else the open file. Says so when there is neither. */
  private folderOrFile(folder: vscode.WorkspaceFolder | undefined): Asked | undefined {
    if (folder) {
      if (this.client?.state === ClientState.Running) return { client: this.client, name: folder.name, uri: folder.uri, params: { rootUri: this.rootUri(folder) } };
      this.notReady();
      return undefined;
    }
    const cur = this.current();
    if (!cur) return undefined;
    const uri = cur.editor.document.uri;
    return { client: cur.client, name: vscode.workspace.asRelativePath(uri), uri, params: { textDocument: { uri: cur.client.code2ProtocolConverter.asUri(uri) } } };
  }

  /** The same, with the folder that holds the open file in place of the file. */
  private folderAsked(folder: vscode.WorkspaceFolder | undefined): Asked | undefined {
    const asked = this.folderOrFile(folder);
    const holder = asked && vscode.workspace.getWorkspaceFolder(asked.uri);
    return holder ? { ...asked, params: { rootUri: this.rootUri(holder) } } : asked;
  }

  /**
   * Connect Folder, and a database for one file: Troth is started if it
   * does not run, the request is filed, and Troth comes forward where the
   * user chooses the database and approves. Nothing is approved from here.
   */
  async bind(what: 'folder' | 'file', folder?: vscode.WorkspaceFolder): Promise<void> {
    const asked = what === 'folder' ? this.folderAsked(folder) : this.folderOrFile(undefined);
    if (!asked) return;
    if (!(await this.trothRunning(asked.uri))) return;
    let res: BindingResult;
    try {
      res = await asked.client.sendRequest<BindingResult>('troth/requestBinding', asked.params);
    } catch (e) {
      return this.showError(e);
    }
    this.sayRequested(res);
  }

  /** Says what became of a request that the user answers in Troth. */
  private sayRequested(res: BindingResult): void {
    this.scheduleRefresh();
    switch (res.state) {
      case 'pending':
        void vscode.window.showInformationMessage(`Troth is open at your request. ${res.reason || 'Approve it in Troth.'}`);
        break;
      case 'bound':
        void vscode.window.showInformationMessage(res.reason || 'This folder is approved in Troth.');
        break;
      default:
        void vscode.window.showWarningMessage(res.reason || 'Troth could not take the request.');
    }
  }

  // ---- choosing a database -----------------------------------------------

  /**
   * Choose Database: lists the databases approved for the folder that holds
   * the files and folders, and gives them the one picked. That needs no answer
   * in Troth, as nothing is offered that was not approved. The explorer passes
   * what was clicked and the whole selection; elsewhere it is the open file.
   */
  async chooseDatabase(clicked?: vscode.Uri, selected?: vscode.Uri[], actions?: 'with actions'): Promise<void> {
    const uris = clickedOrOpen(clicked, selected);
    const first = uris[0];
    if (!first) return;
    await this.start(); // chosen in the explorer, it may be the first thing asked of this extension
    if (!this.client || this.client.state !== ClientState.Running) return this.notReady();
    const isAway = (await this.statusOf(first))?.state === 'not-running';
    if (isAway && (await this.pickWithoutDatabase(uris)) !== 'other') return;
    if (!(await this.trothRunning(first))) return;
    try {
      const paths = await this.pathParams(uris);
      const answer = await this.choicesFor(paths);
      // A folder that is not approved yet has nothing to choose from: Troth asks the user first.
      if (answer.state === 'unbound') {
        if (isAway || (await this.pickWithoutDatabase(uris)) === 'other') await this.requestPaths(paths);
        return;
      }
      if (answer.state !== 'bound') return void vscode.window.showWarningMessage(advice(answer.state, answer.action, answer.reason) || answer.reason);
      const pick = await this.pickDatabase(answer, actions !== undefined);
      if (pick === 'actions') await this.showActions();
      else if (pick === 'other') await this.requestPaths(paths);
      else if (pick === 'dialect') await this.chooseDialect(first, uris);
      else if (pick === 'share') await this.shareChoice(first, paths[0], answer);
      else if (pick) await this.giveDatabase(paths, pick === 'clear' ? '' : pick.choose);
    } catch (e) {
      if ((e as { code?: number }).code === ERROR_UNKNOWN_METHOD) return void vscode.window.showInformationMessage('Update Troth to choose a database here: the one that is running does not know this yet.');
      this.showError(e);
    }
  }

  /** Offers what there is without a database: to connect one, which the caller does, or a dialect. */
  private async pickWithoutDatabase(uris: vscode.Uri[]): Promise<Pick | undefined> {
    const picked = await showList(rowsWithoutDatabase(), { placeHolder: 'No database is approved here' });
    if (picked?.pick === 'dialect') await this.chooseDialect(uris[0], uris);
    return picked?.pick;
  }

  /** Lets the user say how to read the SQL of files and folders that have no database. */
  async chooseDialect(clicked?: vscode.Uri, selected?: vscode.Uri[]): Promise<void> {
    const uris = clickedOrOpen(clicked, selected).map((uri) => uri.toString());
    if (!uris.length) return;
    const own = ownDialect(this.dialects(), uris);
    const row = (dialect: string, label: string, description = '') => ({ label: (dialect === own ? '$(check) ' : '$(blank) ') + label, description, dialect });
    const rows = [row('', 'By Folder or Text', 'As the folder above, else as the text looks'), ...Object.entries(DIALECTS).map(([id, name]) => row(id, name))];
    const [only, ...others] = uris;
    const what = only && !others.length ? vscode.workspace.asRelativePath(vscode.Uri.parse(only)) : `${uris.length} files and folders`;
    const picked = await showList(rows, { title: `SQL Dialect of ${what}`, placeHolder: 'For SQL without a database; a database always uses its own' });
    if (!picked) return;
    await this.state.update(DIALECTS_KEY, withDialect(this.dialects(), uris, picked.dialect));
    await this.configure();
    this.colours?.schedule();
    this.scheduleRefresh();
  }

  private async choicesFor(paths: PathParam[]): Promise<ChoicesResult> {
    const ask = () => this.client!.sendRequest<ChoicesResult>('troth/choices', { paths });
    const answer = await ask();
    if (answer.state !== 'rules-unknown') return answer;
    await this.syncRules(true); // just started: Troth has not seen the rule file yet
    return ask();
  }

  private async pathParams(uris: vscode.Uri[]): Promise<PathParam[]> {
    return Promise.all(
      uris.map(async (uri) => ({
        uri: this.client!.code2ProtocolConverter.asUri(uri),
        folder: ((await vscode.workspace.fs.stat(uri)).type & vscode.FileType.Directory) !== 0,
      })),
    );
  }

  private async pickDatabase(answer: ChoicesResult, withActions: boolean): Promise<Pick | undefined> {
    const items = menuRows(answer, withActions).map((row) => ({ ...row, kind: row.pick ? vscode.QuickPickItemKind.Default : vscode.QuickPickItemKind.Separator }));
    const picked = await showList(items, {
      title: `Database for ${pathsTitle(answer.paths)}`,
      placeHolder: appliesNow(answer.paths),
      matchOnDescription: true,
    });
    return picked?.pick;
  }

  /** Gives the paths an approved database, or with '' takes their own choice away. */
  private async giveDatabase(paths: PathParam[], choice: string): Promise<void> {
    const now = await this.client!.sendRequest<ChoicesResult>('troth/choose', { paths, choice });
    this.scheduleRefresh();
    vscode.window.setStatusBarMessage(`Troth: ${pathsTitle(now.paths)}. ${appliesNow(now.paths)}.`, SAID_FOR_MS);
  }

  /** Offers the own choice of a file or folder as a rule for the team. */
  private async shareChoice(uri: vscode.Uri, path: PathParam | undefined, answer: ChoicesResult): Promise<void> {
    const choice = sharedChoice(answer);
    const folder = vscode.workspace.getWorkspaceFolder(uri);
    if (choice && folder && path) await this.sharing.share(this.client!, folder, path, choice.aliases, choice.database);
  }

  /** Asks for a database the root is not approved for. The user chooses it in Troth. */
  private async requestPaths(paths: PathParam[]): Promise<void> {
    this.sayRequested(await this.client!.sendRequest<BindingResult>('troth/requestBinding', { paths }));
  }

  async openObject(): Promise<void> {
    const cur = this.current();
    if (!cur) return;
    const conv = cur.client.code2ProtocolConverter;
    try {
      const r = await cur.client.sendRequest<{ delivered: boolean }>('troth/openInTroth', {
        textDocument: { uri: conv.asUri(cur.editor.document.uri) },
        position: conv.asPosition(cur.editor.selection.active),
      });
      if (!r.delivered) this.sayNoWindow();
    } catch (e) {
      this.showError(e);
    }
  }

  async previewStatement(): Promise<void> {
    const cur = this.current();
    if (!cur) return;
    const conv = cur.client.code2ProtocolConverter;
    const sel = cur.editor.selection;
    const params: Record<string, unknown> = { textDocument: { uri: conv.asUri(cur.editor.document.uri) }, show: true };
    if (sel.isEmpty) params['position'] = conv.asPosition(sel.active);
    else params['range'] = conv.asRange(sel);
    try {
      const r = await cur.client.sendRequest<PreviewResult>('troth/previewStatement', params);
      const why = r.reasons.filter((x) => x !== '').join(' ');
      void vscode.window.showInformationMessage(r.shown ? 'Shown in Troth. Nothing was run.' : `Troth's window is not open, so the preview was not shown. Nothing was run. ${why}`.trim());
    } catch (e) {
      this.showError(e);
    }
  }

  /** Ends the folder's approval in Troth. Taking access away needs no approval, so it is done at once. */
  async disconnectFolder(folder?: vscode.WorkspaceFolder): Promise<void> {
    const asked = this.folderAsked(folder);
    if (!asked) return;
    let res: BindingResult;
    try {
      res = await asked.client.sendRequest<BindingResult>('troth/disconnectFolder', asked.params);
    } catch (e) {
      return this.showError(e);
    }
    this.scheduleRefresh();
    if (res.state === 'unbound') void vscode.window.showInformationMessage(res.reason || 'Troth no longer gives names to this folder.');
    else void vscode.window.showWarningMessage(res.reason || 'Troth could not disconnect this folder.');
  }

  // ---- troth: documents ------------------------------------------------

  private async objectText(uri: vscode.Uri): Promise<string> {
    const wire = wireUriFrom(uri);
    if (!wire) return '-- Troth cannot read this object address.\n';
    if (!this.client || this.client.state !== ClientState.Running) return '-- Troth is not connected.\n';
    try {
      const r = await this.client.sendRequest<{ text: string }>('troth/objectText', { uri: wire });
      return r.text;
    } catch (e) {
      return `-- ${(e as { message?: string }).message ?? 'Troth could not show this object.'}\n`;
    }
  }
}

// Runs inside the extension host. Folder `unbound` is not approved; folder
// `bound` is approved (the grants file was prepared by runTest.ts) for the
// demo's shop-dev / Billing, with Archive as a further database. Billing and
// Archive both have a dbo.Orders, with different columns: the regression case
// of design/editor-plugins.md.

import * as assert from 'node:assert/strict';
import * as path from 'node:path';
import * as vscode from 'vscode';

interface Api {
  statusText(): string;
  clientState(): string;
  off(): string;
  program(): string;
  stringColours(uri: vscode.Uri): string[];
  colouringEnded(uri: vscode.Uri): string;
  listsShown(): number;
  status(uri: vscode.Uri): Promise<{ state: string; action: string; request?: string; target?: { connection?: string; databaseName?: string } } | undefined>;
  request(method: string, params: unknown): Promise<any>;
  uriOf(uri: vscode.Uri): string;
  refresh(): Promise<void>;
  sideBar(): { state: string; items: { folder: vscode.WorkspaceFolder; row: { description: string; kind: string } }[] };
}

/**
 * Runs a command that opens one of Troth's lists, and comes back once the list
 * is there. done ends when the command has: after a row was accepted.
 */
async function openList(api: Api, command: string, ...args: unknown[]): Promise<{ done: Thenable<unknown> }> {
  const before = api.listsShown();
  const done = vscode.commands.executeCommand(command, ...args);
  await until('the list', () => api.listsShown() > before);
  await new Promise((r) => setTimeout(r, 700)); // it is drawn
  return { done };
}

async function until<T>(what: string, fn: () => Promise<T | undefined | false> | T | undefined | false, ms = 30000): Promise<T> {
  const end = Date.now() + ms;
  let last: unknown;
  while (Date.now() < end) {
    try {
      const v = await fn();
      if (v) return v;
      last = 'last value ' + JSON.stringify(v);
    } catch (e) {
      last = e;
    }
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`timed out waiting for ${what}${last ? ': ' + String(last) : ''}`);
}

const BILLING_ORDERS = ['Id', 'PlacedAt', 'CustomerId', 'Total'];
const ARCHIVE_ORDERS = ['ArchiveId', 'OrderId', 'ArchivedAt'];

const tests: [string, (api: Api, unbound: vscode.Uri, bound: vscode.Uri) => Promise<void>][] = [];
const test = (name: string, fn: (api: Api, unbound: vscode.Uri, bound: vscode.Uri) => Promise<void>) => tests.push([name, fn]);

function php(dir: vscode.Uri) {
  return vscode.Uri.joinPath(dir, 'src', 'Orders.php');
}
function sql(dir: vscode.Uri) {
  return vscode.Uri.joinPath(dir, 'query.sql');
}
async function open(uri: vscode.Uri): Promise<vscode.TextEditor> {
  const doc = await vscode.workspace.openTextDocument(uri);
  return vscode.window.showTextDocument(doc);
}
function afterDot(doc: vscode.TextDocument, needle: string): vscode.Position {
  const text = doc.getText();
  return doc.positionAt(text.indexOf(needle) + needle.length);
}
async function complete(uri: vscode.Uri, pos: vscode.Position): Promise<string[]> {
  const list = await vscode.commands.executeCommand<vscode.CompletionList>('vscode.executeCompletionItemProvider', uri, pos);
  return list.items.map((i) => (typeof i.label === 'string' ? i.label : i.label.label));
}

test('starts the real proxy and reaches the demo app', async (api) => {
  await until('client running', () => api.clientState() === 'Running');
  assert.equal(api.off(), '');
  // No path is set: the extension talks through the troth-editor it carries.
  assert.equal(api.program(), 'bundled');
});

test('unbound folder: status is unbound with action bind-folder, status bar says so', async (api, unbound) => {
  const editor = await open(php(unbound));
  const s = await until('unbound status', async () => {
    const st = await api.status(editor.document.uri);
    return st && st.state === 'unbound' ? st : undefined;
  });
  assert.equal(s.action, 'bind-folder');
  await api.refresh();
  assert.match(api.statusText(), /^Troth \u00b7 Not connected/);
});

/** The coloured words of a document, as "word:kind", from Troth's semantic tokens. */
async function colours(doc: vscode.TextDocument): Promise<string[]> {
  const legend = await vscode.commands.executeCommand<vscode.SemanticTokensLegend>('vscode.provideDocumentSemanticTokensLegend', doc.uri);
  const tokens = await vscode.commands.executeCommand<vscode.SemanticTokens>('vscode.provideDocumentSemanticTokens', doc.uri);
  if (!legend || !tokens) return [];
  const out: string[] = [];
  let line = 0;
  let char = 0;
  for (let i = 0; i < tokens.data.length; i += 5) {
    line += tokens.data[i]!;
    char = tokens.data[i] === 0 ? char + tokens.data[i + 1]! : tokens.data[i + 1]!;
    const word = doc.getText(new vscode.Range(line, char, line, char + tokens.data[i + 2]!));
    out.push(word + ':' + legend.tokenTypes[tokens.data[i + 3]!]);
  }
  return out;
}

test('unbound folder: SQL in a PHP string is coloured, with no database behind it', async (_api, unbound) => {
  const editor = await open(php(unbound));
  const got = await until('colours', async () => {
    const c = await colours(editor.document);
    return c.length ? c : undefined;
  });
  assert.deepEqual(got, ['SELECT:keyword', 'FROM:keyword', 'AS:keyword', 'JOIN:keyword', 'ON:keyword', '=:operator']);
});

test('unbound folder: a SQL file is coloured', async (_api, unbound) => {
  const editor = await open(sql(unbound));
  const got = await until('colours', async () => {
    const c = await colours(editor.document);
    return c.length ? c : undefined;
  });
  assert.deepEqual(got, ['SELECT:keyword', 'FROM:keyword', 'AS:keyword']);
});

const ts = (dir: vscode.Uri) => vscode.Uri.joinPath(dir, 'src', 'orders.ts');

test('unbound folder: SQL in a TypeScript string is coloured over the language\'s own colours, and the status bar stays empty', async (api, unbound) => {
  const editor = await open(ts(unbound));
  const got = await until('colours', () => {
    const colours = api.stringColours(editor.document.uri);
    if (colours.length) return colours;
    throw new Error('no colours; the last colouring: ' + api.colouringEnded(editor.document.uri)); // said if the wait is in vain
  });
  assert.deepEqual(got, ['SELECT:keyword', 'FROM:keyword', 'WHERE:keyword', '=:operator']);
  const legend = await vscode.commands.executeCommand<vscode.SemanticTokensLegend | undefined>('vscode.provideDocumentSemanticTokensLegend', editor.document.uri);
  assert.ok(!legend?.tokenTypes.includes('keyword'), 'Troth took the place of the semantic colours of TypeScript');
  await api.refresh();
  assert.equal(api.statusText(), '');
});

test('bound folder: a TypeScript string gets columns, name colours and a warning', async (api, _unbound, bound) => {
  const editor = await open(ts(bound));
  await until('names coloured', () => api.stringColours(editor.document.uri).includes('Id:property'));
  const labels = await complete(editor.document.uri, afterDot(editor.document, 'SELECT o.'));
  for (const column of BILLING_ORDERS) assert.ok(labels.includes(column), 'missing ' + column);
  const warned = await until('the warning', () => vscode.languages.getDiagnostics(editor.document.uri).find((d) => d.source === 'Troth'));
  assert.equal(editor.document.getText(warned.range), 'Nope');
});

test('unbound folder: completion in a PHP string returns no names', async (api, unbound) => {
  const editor = await open(php(unbound));
  const labels = await complete(editor.document.uri, afterDot(editor.document, 'SELECT o.'));
  for (const column of [...BILLING_ORDERS, ...ARCHIVE_ORDERS]) assert.ok(!labels.includes(column), 'unexpected name ' + column);
});

test('unbound folder: explainTarget answers with the rule file it knows of', async (api, unbound) => {
  const editor = await open(php(unbound));
  const res = await until('explanation', async () => {
    const r = await api.request('troth/explainTarget', { textDocument: { uri: api.uriOf(editor.document.uri) } });
    return r?.rules ? r : undefined;
  });
  // Completion in an unbound folder asks Troth by itself, so it may wait already.
  assert.ok(['unbound', 'pending'].includes(res.state), 'state ' + res.state);
  assert.equal(res.rules.missing, true);
  assert.deepEqual(res.candidates, []);
});

test('bind this file: asks for the one file, and the folder waits for approval', async (api, unbound) => {
  const editor = await open(sql(unbound));
  const res = await api.request('troth/requestBinding', { textDocument: { uri: api.uriOf(editor.document.uri) } });
  assert.equal(res.state, 'pending');
  assert.match(res.reason, /this file/);
  await until('pending status', async () => (await api.status(editor.document.uri))?.state === 'pending');
});

test('bind this folder: request is pending, status says approve in Troth', async (api, unbound) => {
  const editor = await open(php(unbound));
  await vscode.commands.executeCommand('troth.bindFolder');
  const s = await until('pending status', async () => {
    const st = await api.status(editor.document.uri);
    return st && st.state === 'pending' ? st : undefined;
  });
  assert.equal(s.action, 'wait');
  assert.ok(s.request);
  await api.refresh();
  assert.match(api.statusText(), /^Troth \u00b7 Approve in Troth/);
});

test('bound folder: status bar shows the target', async (api, _u, bound) => {
  const editor = await open(php(bound));
  const s = await until('bound status', async () => {
    const st = await api.status(editor.document.uri);
    if (st?.state !== 'bound') throw new Error('status ' + JSON.stringify(st));
    return st;
  });
  assert.equal(s.target?.databaseName, 'Billing');
  await until('status bar text', async () => {
    await api.refresh();
    return api.statusText().startsWith('Troth \u00b7 shop-dev / Billing');
  });
});

test('regression: PHP string, `o.` completes the columns of Billing.dbo.Orders only', async (api, _u, bound) => {
  const editor = await open(php(bound));
  const pos = afterDot(editor.document, 'SELECT o.');
  const labels = await until('Billing columns', async () => {
    const l = await complete(editor.document.uri, pos);
    return l.includes('CustomerId') ? l : undefined;
  });
  for (const c of BILLING_ORDERS) assert.ok(labels.includes(c), 'missing ' + c);
  for (const c of ARCHIVE_ORDERS) assert.ok(!labels.includes(c), 'Archive column offered: ' + c);
});

test('regression: the alias of Archive.dbo.Orders completes Archive\'s columns only, so Archive is there and kept apart', async (api, _u, bound) => {
  const editor = await open(php(bound));
  const pos = afterDot(editor.document, 'ON a.');
  const labels = await until('Archive columns', async () => {
    const l = await complete(editor.document.uri, pos);
    return l.includes('ArchiveId') ? l : undefined;
  });
  for (const c of ARCHIVE_ORDERS) assert.ok(labels.includes(c), 'missing ' + c);
  for (const c of ['PlacedAt', 'CustomerId', 'Total']) assert.ok(!labels.includes(c), 'Billing column offered: ' + c);
});

test('unbound folder: a SQL file gets keywords and functions, and no names', async (_api, unbound) => {
  const editor = await open(sql(unbound));
  const end = editor.document.lineAt(editor.document.lineCount - 1).range.end;
  await editor.edit((b) => b.insert(end, '\nSELECT dated'));
  const pos = editor.document.lineAt(editor.document.lineCount - 1).range.end;
  const labels = await until('functions', async () => {
    const l = await complete(editor.document.uri, pos);
    return l.includes('DATEDIFF') ? l : undefined;
  });
  assert.ok(!labels.includes('CustomerId'), 'a name without a database: ' + labels.join(','));
  await vscode.commands.executeCommand('workbench.action.files.revert');
});

test('SQL file: Troth suggests automatically, and answers when asked directly', async (api, _u, bound) => {
  const editor = await open(sql(bound));
  const pos = afterDot(editor.document, 'SELECT o.');
  const labels = await until('automatic names', async () => {
    const l = await complete(editor.document.uri, pos);
    return l.includes('CustomerId') ? l : undefined;
  });
  assert.ok(labels.includes('CustomerId'));
  const res = await until('explicit completion', async () => {
    const r = await api.request('textDocument/completion', { textDocument: { uri: api.uriOf(editor.document.uri) }, position: { line: pos.line, character: pos.character }, context: { triggerKind: 1 } });
    const items = Array.isArray(r) ? r : (r?.items ?? []);
    return items.length ? items : undefined;
  });
  assert.ok(res.some((i: { label: string }) => i.label === 'CustomerId'));
  // dbo.Orders without a database is the folder's own: Billing, never Archive.
  for (const c of ARCHIVE_ORDERS) assert.ok(!res.some((i: { label: string }) => i.label === c), 'Archive column offered: ' + c);
});

test('Complete here: puts in the chosen name, and nothing once the text has changed meanwhile', async (_api, _u, bound) => {
  const editor = await open(sql(bound));
  const before = editor.document.getText();
  const pos = afterDot(editor.document, 'SELECT o.');
  await until('names', async () => (await complete(editor.document.uri, pos)).includes('CustomerId'));
  const choose = async (meanwhile: () => Thenable<unknown>) => {
    editor.selection = new vscode.Selection(pos, pos);
    const done = vscode.commands.executeCommand('troth.completeHere');
    await new Promise((r) => setTimeout(r, 1500)); // the list opens
    await meanwhile();
    await vscode.commands.executeCommand('workbench.action.acceptSelectedQuickOpenItem');
    await done;
  };
  await choose(async () => undefined);
  assert.notEqual(editor.document.getText(), before, 'the chosen name was not put in');
  await vscode.commands.executeCommand('workbench.action.files.revert');
  const line = '-- a new first line\n';
  await choose(() => editor.edit((b) => b.insert(new vscode.Position(0, 0), line)));
  assert.equal(editor.document.getText().replace(/\r/g, ''), (line + before).replace(/\r/g, ''), 'a name went into text it was not made for');
  await vscode.commands.executeCommand('workbench.action.files.revert');
});

/** The actions the lightbulb shows for a place. */
function actionsAt(doc: vscode.TextDocument, at: vscode.Position): Thenable<vscode.CodeAction[]> {
  return vscode.commands.executeCommand<vscode.CodeAction[]>('vscode.executeCodeActionProvider', doc.uri, new vscode.Range(at, at));
}
const isStarAction = (action: vscode.CodeAction) => action.title === 'Write * out as column names';

test('lightbulb: a * is written out where it stands for columns, and nothing is offered elsewhere', async (_api, _u, bound) => {
  const editor = await open(sql(bound));
  const doc = editor.document;
  const before = doc.getText();
  await editor.edit((b) => b.insert(doc.lineAt(doc.lineCount - 1).range.end, '\nSELECT c.* FROM dbo.Orders AS c WHERE c.Id = 2 * 3;'));
  const star = afterDot(doc, 'SELECT c.');
  const action = await until('the action', async () => (await actionsAt(doc, star)).find(isStarAction));
  assert.equal(action.kind?.value, 'refactor.rewrite');
  for (const elsewhere of ['SELECT c.* FR', 'c.Id = 2 *']) assert.ok(!(await actionsAt(doc, afterDot(doc, elsewhere))).some(isStarAction), 'offered at ' + elsewhere);
  const run = () => vscode.commands.executeCommand(action.command!.command, ...action.command!.arguments!);

  // Text that has changed since is left alone.
  await editor.edit((b) => b.insert(new vscode.Position(0, 0), '-- new\n'));
  const changed = doc.getText();
  await run();
  assert.equal(doc.getText(), changed, 'the * was replaced in text the action was not made for');

  editor.selection = new vscode.Selection(afterDot(doc, 'SELECT c.'), afterDot(doc, 'SELECT c.'));
  await vscode.commands.executeCommand('editor.action.codeAction', { kind: 'refactor.rewrite', apply: 'first' });
  const written = BILLING_ORDERS.map((column) => 'c.' + column).join(', ');
  await until('the names', () => doc.getText().includes(`SELECT ${written} FROM dbo.Orders AS c`));
  await vscode.commands.executeCommand('undo');
  assert.equal(doc.getText(), changed, 'one undo takes it back');
  await vscode.commands.executeCommand('workbench.action.files.revert');
  assert.equal(doc.getText(), before);
});

test('Write * Out: the command takes the * of the cursor\'s line, also in a TypeScript string', async (_api, _u, bound) => {
  const editor = await open(ts(bound));
  const doc = editor.document;
  await editor.edit((b) => b.insert(doc.lineAt(doc.lineCount - 1).range.end, '\nexport const all = "SELECT * FROM dbo.Orders";'));
  const last = doc.lineCount - 1;
  editor.selection = new vscode.Selection(last, 3, last, 3);
  await until('the names', async () => {
    await vscode.commands.executeCommand('troth.writeStarOut');
    return doc.lineAt(last).text === `export const all = "SELECT ${BILLING_ORDERS.join(', ')} FROM dbo.Orders";`;
  });
  await vscode.commands.executeCommand('workbench.action.files.revert');
});

test('side bar: each folder with its database and state, with no file open', async (api, _u, bound) => {
  await vscode.commands.executeCommand('workbench.action.closeAllEditors');
  await vscode.commands.executeCommand('troth.folders.focus');
  const rows = () => Object.fromEntries(api.sideBar().items.map(({ folder, row }) => [folder.name, `${row.description} (${row.kind})`]));
  await until('the folders', () => api.sideBar().state === 'folders' && rows()['unbound'] === 'Approve in Troth (notConnected)');
  assert.match(rows()['bound']!, /^shop-dev \/ Billing.* \(connected\)$/);

  const item = api.sideBar().items.find(({ folder }) => folder.name === 'bound')!;
  await vscode.commands.executeCommand('troth.explainTarget', item); // writes to the output; it must not ask for a file
  await vscode.commands.executeCommand('troth.openTroth');
  const answer = await api.request('troth/openInTroth', { rootUri: api.uriOf(bound) });
  assert.equal(answer.delivered, true);
});

test('bound folder: tables and columns are coloured as such, and a name the database lacks is warned of', async (_api, _u, bound) => {
  const editor = await open(sql(bound));
  const end = editor.document.lineAt(editor.document.lineCount - 1).range.end;
  await editor.edit((b) => b.insert(end, '\nSELECT x.CustomerId, x.Nope FROM dbo.Orders AS x JOIN dbo.Gone g ON 1 = 1;'));
  const got = await until('names coloured', async () => {
    const c = await colours(editor.document);
    return c.includes('dbo.Orders:class') ? c : undefined;
  });
  assert.ok(got.includes('CustomerId:property'), got.join(' '));
  assert.ok(!got.some((c) => c.startsWith('Nope:') || c.startsWith('dbo.Gone:')), got.join(' '));
  const warnings = await until('warnings', () => {
    const d = vscode.languages.getDiagnostics(editor.document.uri).filter((one) => one.source === 'Troth');
    return d.length >= 2 ? d : undefined;
  });
  assert.deepEqual(warnings.map((d) => d.message).sort(), ['Nope is not a column of dbo.Orders.', 'dbo.Gone is not among the tables and views Troth read in Billing.']);
  assert.ok(warnings.every((d) => d.severity === vscode.DiagnosticSeverity.Warning));
  await vscode.commands.executeCommand('workbench.action.files.revert');
});

test('go to definition opens a read-only troth: document with the object text', async (api, _u, bound) => {
  const editor = await open(php(bound));
  const pos = afterDot(editor.document, 'Billing.dbo.Ord');
  const locations = await until('definition', async () => {
    const l = await vscode.commands.executeCommand<(vscode.Location | vscode.LocationLink)[]>('vscode.executeDefinitionProvider', editor.document.uri, pos);
    return l && l.length ? l : undefined;
  });
  const first = locations[0]!;
  const uri = 'targetUri' in first ? first.targetUri : first.uri;
  assert.equal(uri.scheme, 'troth');
  const doc = await vscode.workspace.openTextDocument(uri);
  assert.match(doc.getText(), /CustomerId/);
});

test('troth: documents are not served for addresses the server does not know', async () => {
  const doc = await vscode.workspace.openTextDocument(vscode.Uri.parse('troth://object/p-nope/none/dbo/Nothing'));
  assert.match(doc.getText(), /^-- /);
});

test('rule file: saved in an approved folder, sent, and the server suspends the grant until reviewed', async (api, _u, bound) => {
  const editor = await open(php(bound));
  const explain = () => api.request('troth/explainTarget', { textDocument: { uri: api.uriOf(editor.document.uri) } });
  await until('rules known as missing', async () => (await explain()).rules?.missing === true);
  const file = vscode.Uri.joinPath(bound, '.troth', 'scope.toml');
  await vscode.workspace.fs.writeFile(file, new TextEncoder().encode('[[rule]]\npath = "src/**/*.php"\ntarget = "billing"\n'));
  const s = await until('suspended after the rule file changed', async () => {
    const st = await api.status(editor.document.uri);
    return st?.state === 'suspended' ? st : undefined;
  });
  assert.equal(s.action, 'review-in-troth');
  await api.refresh();
  assert.match(api.statusText(), /review in Troth/);
  await vscode.workspace.fs.delete(file);
  await until('bound again after the file is deleted', async () => (await api.status(editor.document.uri))?.state === 'bound');
  await vscode.workspace.fs.delete(vscode.Uri.joinPath(bound, '.troth'), { recursive: true });
});

test('Choose Database: a closed folder in the explorer gets an approved database, and picking it again clears it', async (api, _u, bound) => {
  const folder = vscode.Uri.joinPath(bound, 'src');
  const paths = [{ uri: api.uriOf(folder), folder: true }];
  await vscode.commands.executeCommand('workbench.action.closeAllEditors');
  /** Opens the menu as the explorer does, and picks its first database: the ticked or only one. */
  const pickFirst = async () => {
    const { done } = await openList(api, 'troth.chooseDatabase', folder, [folder]);
    await vscode.commands.executeCommand('workbench.action.acceptSelectedQuickOpenItem');
    await done;
    return (await api.request('troth/choices', { paths })).paths[0];
  };
  const chosen = await pickFirst();
  assert.equal(chosen.from, 'its own choice');
  assert.match(chosen.applies, /Billing$/);
  // A file below the folder says where its database comes from.
  const below = await api.request('troth/choices', { paths: [{ uri: api.uriOf(php(bound)), folder: false }] });
  assert.equal(below.paths[0].from, 'the folder src');
  const cleared = await pickFirst();
  assert.equal(cleared.own, undefined);
  assert.equal(cleared.from, 'the default approved in Troth');
});

test('Share with Team: shows the rule as a difference and writes it only when agreed', async (api, _u, bound) => {
  const folder = vscode.Uri.joinPath(bound, 'src');
  const paths = [{ uri: api.uriOf(folder), folder: true }];
  const file = vscode.Uri.joinPath(bound, '.troth', 'scope.toml');
  await vscode.commands.executeCommand('workbench.action.closeAllEditors');
  const { choices } = await api.request('troth/choices', { paths });
  await api.request('troth/choose', { paths, choice: choices[0].id });
  const { done } = await openList(api, 'troth.chooseDatabase', folder, [folder]); // at the ticked database
  for (let i = 0; i < choices.length + 1; i++) await vscode.commands.executeCommand('workbench.action.quickOpenSelectNext'); // over Clear Choice
  await vscode.commands.executeCommand('workbench.action.acceptSelectedQuickOpenItem');
  await new Promise((r) => setTimeout(r, 1000)); // the name of the alias is asked for, and suggested
  await vscode.commands.executeCommand('workbench.action.acceptSelectedQuickOpenItem');
  const proposed = await until('the difference', () => {
    const input = vscode.window.tabGroups.activeTabGroup.activeTab?.input;
    return input instanceof vscode.TabInputTextDiff ? vscode.workspace.textDocuments.find((d) => d.uri.toString() === input.modified.toString()) : undefined;
  });
  assert.match(proposed.getText(), /path = "src\/\*\*"\ntarget = "billing"/);
  await assert.rejects(async () => vscode.workspace.fs.stat(file), 'written before it was agreed');
  await until('the rule added', async () => {
    await vscode.commands.executeCommand('notification.acceptPrimaryAction');
    return vscode.window.activeTextEditor?.document.uri.toString() === file.toString();
  });
  await done;
  assert.equal(vscode.window.activeTextEditor!.document.getText(), proposed.getText());
  await until('to be reviewed in Troth', async () => (await api.status(php(bound)))?.state === 'suspended');
  await vscode.commands.executeCommand('workbench.action.closeAllEditors');
  await vscode.workspace.fs.delete(vscode.Uri.joinPath(bound, '.troth'), { recursive: true });
  await until('bound again', async () => (await api.request('troth/choices', { paths })).state === 'bound');
  await api.request('troth/choose', { paths, choice: '' });
});

test('SQL Dialect: a folder without a database is read as the chosen engine, and as before once that is taken back', async (api, unbound) => {
  const folder = vscode.Uri.joinPath(unbound, 'src');
  const editor = await open(sql(unbound));
  await editor.edit((b) => b.insert(new vscode.Position(0, 0), 'SELECT lines FROM t;\n'));
  /** Opens the list as the explorer's menu does, and goes down to a row of it. */
  const pick = async (down: number) => {
    const { done } = await openList(api, 'troth.chooseDialect', unbound, [unbound, folder]);
    for (let i = 0; i < down; i++) await vscode.commands.executeCommand('workbench.action.quickOpenSelectNext');
    await vscode.commands.executeCommand('workbench.action.acceptSelectedQuickOpenItem');
    await done;
  };
  const isKeyword = async () => (await colours(editor.document)).includes('lines:keyword');
  assert.ok(!(await isKeyword()), 'only MySQL reserves LINES');
  await pick(3); // MySQL
  await until('LINES coloured as a keyword', isKeyword);
  await until('the dialect in the status bar', () => api.statusText().endsWith(' \u00b7 MySQL and MariaDB'));
  await pick(0);
  await until('LINES as before', async () => !(await isKeyword()));
  await vscode.commands.executeCommand('workbench.action.files.revert');
});

test('untitled documents get no status', async (api) => {
  const doc = await vscode.workspace.openTextDocument({ language: 'sql', content: 'SELECT 1' });
  await vscode.window.showTextDocument(doc);
  await api.refresh();
  assert.equal(api.statusText(), '');
});

test('side bar: a folder is given a database and connected from its row, with no file open', async (api, unbound, bound) => {
  await vscode.commands.executeCommand('workbench.action.closeAllEditors');
  await vscode.commands.executeCommand('troth.folders.focus');
  const itemOf = (folder: vscode.Uri, kind: string) => until('the row', () => api.sideBar().items.find((item) => item.folder.uri.toString() === folder.toString() && item.row.kind === kind));
  await vscode.commands.executeCommand('troth.bindFolder', await itemOf(unbound, 'notConnected'));
  await until('the request in the row', async () => (await itemOf(unbound, 'notConnected')).row.description === 'Approve in Troth');

  const paths = [{ uri: api.uriOf(bound), folder: true }];
  const { done } = await openList(api, 'troth.chooseDatabase', await itemOf(bound, 'connected'));
  await vscode.commands.executeCommand('workbench.action.acceptSelectedQuickOpenItem');
  await done;
  assert.equal((await api.request('troth/choices', { paths })).paths[0].from, 'its own choice');
  await api.request('troth/choose', { paths, choice: '' });
});

test('disconnect this folder: Troth ends the approval at once and the folder gets no names', async (api, _u, bound) => {
  const editor = await open(php(bound));
  await until('bound before', async () => (await api.status(editor.document.uri))?.state === 'bound');
  await vscode.commands.executeCommand('troth.disconnectFolder');
  await until('unbound after', async () => (await api.status(editor.document.uri))?.state === 'unbound');
  const labels = await complete(editor.document.uri, afterDot(editor.document, 'SELECT o.'));
  for (const c of [...BILLING_ORDERS, ...ARCHIVE_ORDERS]) assert.ok(!labels.includes(c), 'name after disconnect: ' + c);
  await vscode.commands.executeCommand('troth.folders.focus');
  await until('the side bar says so', () => api.sideBar().items.find(({ folder }) => folder.uri.toString() === bound.toString())?.row.kind === 'notConnected');
});

export async function run(): Promise<void> {
  const ext = vscode.extensions.getExtension('troth.troth');
  assert.ok(ext, 'extension not found');
  const api = (await ext.activate()) as Api ?? (ext.exports as Api);
  const folders = vscode.workspace.workspaceFolders ?? [];
  const byName = (n: string) => folders.find((f) => path.basename(f.uri.fsPath) === n)!.uri;
  assert.equal(folders.length, 2, 'multi-root fixture expected');
  let failed = 0;
  for (const [name, fn] of tests) {
    try {
      await fn(api, byName('unbound'), byName('bound'));
      console.log('  ok   ', name);
    } catch (e) {
      failed++;
      console.log('  FAIL ', name, '\n       ', (e as Error).message);
    }
  }
  if (failed) throw new Error(`${failed} of ${tests.length} integration tests failed`);
}

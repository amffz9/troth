// Integration run: builds the real Go program into a temp folder and the
// troth-editor the extension carries into its bin folder, starts
// `troth --demo` (the desktop window, with made-up data) against an isolated
// settings folder, and runs the suite inside VS Code with the extension
// loaded. Nothing is written into the repository or the user's own Troth
// settings: AppData is redirected to the temp folder for every process started.

import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import * as fs from 'node:fs';
import * as os from 'node:os';
import * as path from 'node:path';
import { createHash } from 'node:crypto';
import { downloadAndUnzipVSCode, runTests } from '@vscode/test-electron';

const extensionRoot = path.resolve(__dirname, '..', '..');
const repoRoot = path.resolve(extensionRoot, '..', '..');

function installedVSCode(): string {
  const where = execFileSync('where', ['code'], { encoding: 'utf8' }).split(/\r?\n/).filter(Boolean);
  const cmd = where.find((w) => w.toLowerCase().endsWith('code.cmd')) ?? where[0]!;
  return path.resolve(path.dirname(cmd), '..', 'Code.exe');
}

async function vscodeExecutable(): Promise<{ exe: string; which: string }> {
  try {
    const exe = await Promise.race([
      // TROTH_VSCODE_VERSION names a release, such as one already in .vscode-test, so nothing is fetched.
      downloadAndUnzipVSCode({ cachePath: path.join(extensionRoot, '.vscode-test'), version: process.env.TROTH_VSCODE_VERSION || 'stable' }),
      new Promise<never>((_, reject) => setTimeout(() => reject(new Error('download timed out')), 180_000)),
    ]);
    return { exe, which: 'downloaded stable VS Code' };
  } catch (e) {
    const exe = installedVSCode();
    return { exe, which: `installed VS Code (${exe}); download failed: ${(e as Error).message}` };
  }
}

function copyDir(from: string, to: string): void {
  fs.mkdirSync(to, { recursive: true });
  for (const e of fs.readdirSync(from, { withFileTypes: true })) {
    const a = path.join(from, e.name);
    const b = path.join(to, e.name);
    if (e.isDirectory()) copyDir(a, b);
    else fs.copyFileSync(a, b);
  }
}

/** The canonical root form of internal/editor/scope: local:<drive letter lowercase>:/path */
function rootIdentity(dir: string): string {
  const p = dir.replace(/\\/g, '/');
  return 'local:' + p[0]!.toLowerCase() + p.slice(1);
}

async function main(): Promise<void> {
  const tmp = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'troth-vscode-it-')));
  let app: ChildProcess | undefined;
  try {
    const exe = path.join(tmp, 'troth.exe');
    console.log('building', exe);
    execFileSync('go', ['build', '-o', exe, './cmd/troth'], { cwd: repoRoot, stdio: 'inherit' });
    // The extension under test carries troth-editor, as a packaged one does, and is given no path to Troth.
    execFileSync('go', ['run', 'editors/helper/build.go', path.join(extensionRoot, 'bin')], { cwd: repoRoot, stdio: 'inherit' });

    const ws = path.join(tmp, 'ws');
    copyDir(path.join(extensionRoot, 'test', 'fixture'), ws);
    const unbound = path.join(ws, 'unbound');
    const bound = path.join(ws, 'bound');
    const workspaceFile = path.join(ws, 'it.code-workspace');
    fs.writeFileSync(workspaceFile, JSON.stringify({ folders: [{ path: 'unbound' }, { path: 'bound' }] }));

    // Isolated settings folder for the app and the proxy (Windows reads AppData / LocalAppData).
    const roaming = path.join(tmp, 'appdata', 'Roaming');
    const local = path.join(tmp, 'appdata', 'Local');
    fs.mkdirSync(path.join(roaming, 'Troth'), { recursive: true });
    fs.mkdirSync(local, { recursive: true });

    // The one thing the desktop window would do: approve a folder. The grants file
    // is the app's own format (internal/editor/lsp/grants.go), in the folder the
    // demo keeps apart from real approvals (cmd/troth/editor.go). Only `bound` is
    // approved, for the demo's shop-dev / Billing with Archive as a further
    // database: both have a dbo.Orders, with different columns.
    const fingerprintOfNoRules = createHash('sha256').update('troth scope rules v1\n').digest('hex');
    fs.mkdirSync(path.join(roaming, 'Troth', 'demo'), { recursive: true });
    fs.writeFileSync(
      path.join(roaming, 'Troth', 'demo', 'editor-grants.json'),
      JSON.stringify({
        version: 1,
        grants: [
          {
            root: rootIdentity(bound),
            client: 'vscode integration test',
            approved: new Date().toISOString(),
            target: { profile: 'p-shop', database: 'p-shop/billing', also: ['p-shop/archive'] },
            aliases: {},
            overrides: {},
            rules: { fingerprint: fingerprintOfNoRules, rules: [] },
          },
        ],
      }),
    );

    // Windows names are case-insensitive: drop the inherited spellings before setting ours.
    const env: Record<string, string | undefined> = { ...process.env };
    for (const k of Object.keys(env)) if (['appdata', 'localappdata'].includes(k.toLowerCase())) delete env[k];
    env['AppData'] = roaming;
    env['LocalAppData'] = local;
    app = spawn(exe, ['--demo'], { env, stdio: 'ignore' });
    app.on('exit', (code) => console.log('troth --demo exited', code));
    await new Promise((r) => setTimeout(r, 4000));
    // A second Troth only shows the window of the first and ends.
    if (app.exitCode === 0) throw new Error('troth --demo ended at once. Is "Troth (demo data)" open already? Close it, then run the tests again.');
    if (app.exitCode !== null) throw new Error('troth --demo did not stay running (exit ' + app.exitCode + ')');

    const { exe: vscodeExe, which } = await vscodeExecutable();
    console.log('VS Code:', which);

    const userData = path.join(tmp, 'user-data');
    fs.mkdirSync(path.join(userData, 'User'), { recursive: true });
    fs.writeFileSync(
      path.join(userData, 'User', 'settings.json'),
      JSON.stringify({
        'security.workspace.trust.enabled': false,
        'telemetry.telemetryLevel': 'off',
        'update.mode': 'none',
        'extensions.autoUpdate': false,
      }),
    );

    // Install nothing else: the test host runs with the extension under development only.
    await runTests({
      vscodeExecutablePath: vscodeExe,
      extensionDevelopmentPath: extensionRoot,
      extensionTestsPath: path.join(extensionRoot, 'out', 'test', 'suite.js'),
      extensionTestsEnv: { ...env, TROTH_VSCODE_DEMO: '1', TROTH_IT_UNBOUND: unbound, TROTH_IT_BOUND: bound },
      launchArgs: [workspaceFile, '--user-data-dir', userData, '--extensions-dir', path.join(tmp, 'extensions'), '--disable-extensions', '--skip-welcome', '--skip-release-notes', '--disable-gpu-sandbox'],
    });
  } finally {
    if (app && app.pid && app.exitCode === null) {
      try {
        execFileSync('taskkill', ['/PID', String(app.pid), '/T', '/F'], { stdio: 'ignore' });
      } catch {
        /* already gone */
      }
    }
    await new Promise((r) => setTimeout(r, 500));
    fs.rmSync(tmp, { recursive: true, force: true, maxRetries: 5, retryDelay: 300 });
  }
}

main().then(
  () => console.log('integration test passed'),
  (e) => {
    console.error('integration test failed:', e);
    process.exit(1);
  },
);

import test from 'node:test';
import assert from 'node:assert/strict';
import * as path from 'node:path';
import { bundledHelper, defaultCandidates, findExecutable, proxyEnv, userPathSetting, type SettingsReader } from '../../src/discovery.ts';

const win = { platform: 'win32' as const, env: { LOCALAPPDATA: 'C:\\Users\\a\\AppData\\Local', ProgramFiles: 'C:\\Program Files', PATH: 'C:\\tools;relative\\bin' } };

function settings(v: { globalValue?: string; workspaceValue?: string; workspaceFolderValue?: string }): SettingsReader {
  return { inspect: <T>(key: string) => (key === 'path' ? (v as never as { globalValue?: T }) : undefined) };
}

test('only the user-level value is read, never workspace or folder values', () => {
  assert.equal(userPathSetting(settings({ workspaceValue: 'C:\\repo\\evil.exe', workspaceFolderValue: 'C:\\repo\\evil2.exe' })), '');
  assert.equal(userPathSetting(settings({ globalValue: ' C:\\Troth\\troth.exe ', workspaceValue: 'C:\\repo\\evil.exe' })), 'C:\\Troth\\troth.exe');
});

test('a workspace-only setting does not choose the program', () => {
  const found = findExecutable(settings({ workspaceValue: 'C:\\repo\\evil.exe' }), win, { exists: (f) => f === 'C:\\repo\\evil.exe' });
  assert.equal(found.path, undefined);
});

test('a user setting wins; a bad one is reported and does not fall back', () => {
  const ok = findExecutable(settings({ globalValue: 'D:\\t\\troth.exe' }), win, { exists: () => true });
  assert.deepEqual(ok, { path: 'D:\\t\\troth.exe', source: 'setting', helper: false });
  const bad = findExecutable(settings({ globalValue: 'D:\\t\\troth.exe' }), win, { exists: (f) => f.includes('Programs') });
  assert.deepEqual(bad, { path: undefined, badSetting: 'D:\\t\\troth.exe' });
  const relative = findExecutable(settings({ globalValue: 'troth.exe' }), win, { exists: () => true });
  assert.equal(relative.path, undefined);
});

test('default locations on Windows are in README order, PATH last, relative PATH entries skipped', () => {
  assert.deepEqual(defaultCandidates(win), [
    'C:\\Users\\a\\AppData\\Local\\Programs\\Troth\\troth.exe',
    'C:\\Program Files\\Troth\\troth.exe',
    'C:\\tools\\troth.exe',
  ]);
});

test('macOS and Linux defaults', () => {
  assert.equal(defaultCandidates({ platform: 'darwin', env: {} })[0], '/Applications/Troth.app/Contents/MacOS/troth');
  assert.deepEqual(defaultCandidates({ platform: 'linux', env: { PATH: '/usr/bin:/opt/x' } }), ['/usr/bin/troth', '/opt/x/troth']);
});

test('WSL tries the Windows install through interop, then PATH', () => {
  const wsl = { platform: 'linux' as const, env: { WSL_DISTRO_NAME: 'Ubuntu', PATH: '/usr/bin' } };
  const c = defaultCandidates(wsl, { wslWindowsLocalAppData: '/mnt/c/Users/a/AppData/Local', wslWindowsProgramFiles: '/mnt/c/Program Files' });
  assert.equal(c[0], '/mnt/c/Users/a/AppData/Local/Programs/Troth/troth.exe');
  assert.equal(c[1], '/mnt/c/Program Files/Troth/troth.exe');
});

test('the default is found only when it exists', () => {
  const found = findExecutable(settings({}), win, { exists: (f) => f === 'C:\\Program Files\\Troth\\troth.exe' });
  assert.deepEqual(found, { path: 'C:\\Program Files\\Troth\\troth.exe', source: 'default', helper: false });
});

test('WSLENV carries WSL_DISTRO_NAME/u from WSL only', () => {
  const wsl = { platform: 'linux' as const, env: { WSL_DISTRO_NAME: 'Ubuntu', WSLENV: 'FOO/p' } };
  assert.equal(proxyEnv(wsl)['WSLENV'], 'FOO/p:WSL_DISTRO_NAME/u');
  assert.equal(proxyEnv({ platform: 'linux', env: { WSL_DISTRO_NAME: 'Ubuntu', WSLENV: 'WSL_DISTRO_NAME/u' } })['WSLENV'], 'WSL_DISTRO_NAME/u');
  assert.equal(proxyEnv({ platform: 'win32', env: {} })['WSLENV'], undefined);
});

test('the extension carries troth-editor for the systems it is built for', () => {
  assert.equal(bundledHelper('/ext', 'linux', 'x64'), path.join('/ext', 'bin', 'linux-amd64', 'troth-editor'));
  assert.ok(bundledHelper('/ext', 'win32', 'arm64')!.endsWith('troth-editor.exe'));
  assert.ok(bundledHelper('/ext', 'darwin', 'arm64')!.includes('darwin-arm64'));
  assert.equal(bundledHelper('/ext', 'freebsd', 'x64'), undefined);
  assert.equal(bundledHelper('/ext', 'linux', 'ia32'), undefined);
});

test('its own troth-editor comes before an installed Troth, and after the user\'s setting', () => {
  const bundled = 'C:\\ext\\bin\\windows-amd64\\troth-editor.exe';
  const all = { exists: () => true };
  assert.deepEqual(findExecutable(settings({}), win, all, undefined, bundled), { path: bundled, source: 'bundled', helper: true });
  assert.equal(findExecutable(settings({ globalValue: 'D:\\t\\troth.exe' }), win, all, undefined, bundled).path, 'D:\\t\\troth.exe');
  // A setting may name a troth-editor too; it is then started as one.
  assert.equal((findExecutable(settings({ globalValue: 'D:\\t\\troth-editor.exe' }), win, all) as { helper: boolean }).helper, true);
  // Without one for this system, an installed Troth is used as before.
  const installed = findExecutable(settings({}), win, { exists: (f) => f.includes('Programs') }, undefined, bundled);
  assert.deepEqual(installed, { path: 'C:\\Users\\a\\AppData\\Local\\Programs\\Troth\\troth.exe', source: 'default', helper: false });
});

test('in WSL an installed Windows Troth comes before the Linux troth-editor', () => {
  const wsl = { platform: 'linux' as const, env: { WSL_DISTRO_NAME: 'Ubuntu', PATH: '/usr/bin' } };
  const extra = { wslWindowsLocalAppData: '/mnt/c/Users/a/AppData/Local' };
  const found = findExecutable(settings({}), wsl, { exists: () => true }, extra, '/ext/bin/linux-amd64/troth-editor');
  assert.equal(found.path, '/mnt/c/Users/a/AppData/Local/Programs/Troth/troth.exe');
  const alone = findExecutable(settings({}), wsl, { exists: (f) => f.startsWith('/ext') }, extra, '/ext/bin/linux-amd64/troth-editor');
  assert.equal(alone.path, '/ext/bin/linux-amd64/troth-editor');
});

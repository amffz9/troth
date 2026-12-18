import test from 'node:test';
import assert from 'node:assert/strict';
import { defaultCandidates, findExecutable, proxyEnv, userPathSetting, type SettingsReader } from '../../src/discovery.ts';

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
  assert.deepEqual(ok, { path: 'D:\\t\\troth.exe', source: 'setting' });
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
  assert.deepEqual(found, { path: 'C:\\Program Files\\Troth\\troth.exe', source: 'default' });
});

test('WSLENV carries WSL_DISTRO_NAME/u from WSL only', () => {
  const wsl = { platform: 'linux' as const, env: { WSL_DISTRO_NAME: 'Ubuntu', WSLENV: 'FOO/p' } };
  assert.equal(proxyEnv(wsl)['WSLENV'], 'FOO/p:WSL_DISTRO_NAME/u');
  assert.equal(proxyEnv({ platform: 'linux', env: { WSL_DISTRO_NAME: 'Ubuntu', WSLENV: 'WSL_DISTRO_NAME/u' } })['WSLENV'], 'WSL_DISTRO_NAME/u');
  assert.equal(proxyEnv({ platform: 'win32', env: {} })['WSLENV'], undefined);
});

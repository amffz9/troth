// Finding the program to talk to. It is troth-editor, the small part of Troth
// that this extension carries, unless the user's own settings name another;
// where the extension has none for the system, an installed Troth is looked
// for. The path never comes from a workspace or folder setting, nor from
// anything in the checkout.

import * as path from 'node:path';

/** What a configuration inspection gives; only globalValue is ever read. */
export interface Inspected<T> {
  globalValue?: T;
  workspaceValue?: T;
  workspaceFolderValue?: T;
  defaultValue?: T;
}

export interface SettingsReader {
  inspect<T>(key: string): Inspected<T> | undefined;
}

/** The user-level value of troth.path, or '' when unset. Ignores every other level. */
export function userPathSetting(settings: SettingsReader): string {
  const v = settings.inspect<string>('path')?.globalValue;
  return typeof v === 'string' ? v.trim() : '';
}

export interface Environment {
  platform: NodeJS.Platform;
  env: Record<string, string | undefined>;
}

export interface Probe {
  /** True when a file exists at the absolute path. */
  exists(file: string): boolean;
}

export function isWsl(e: Environment): boolean {
  return e.platform === 'linux' && !!e.env['WSL_DISTRO_NAME'];
}

/** Default install locations in README order; PATH entries come last. */
export function defaultCandidates(e: Environment, extra: { wslWindowsLocalAppData?: string; wslWindowsProgramFiles?: string } = {}): string[] {
  const out: string[] = [];
  const exe = 'troth.exe';
  if (e.platform === 'win32') {
    const local = e.env['LOCALAPPDATA'];
    const pf = e.env['ProgramFiles'];
    if (local) out.push(path.win32.join(local, 'Programs', 'Troth', exe));
    if (pf) out.push(path.win32.join(pf, 'Troth', exe));
    out.push(...pathEntries(e, exe, path.win32));
  } else if (e.platform === 'darwin') {
    out.push('/Applications/Troth.app/Contents/MacOS/troth');
    out.push(...pathEntries(e, 'troth', path.posix));
  } else {
    // From WSL the Windows program is started through interop.
    if (isWsl(e)) {
      if (extra.wslWindowsLocalAppData) out.push(path.posix.join(extra.wslWindowsLocalAppData, 'Programs', 'Troth', exe));
      if (extra.wslWindowsProgramFiles) out.push(path.posix.join(extra.wslWindowsProgramFiles, 'Troth', exe));
      out.push(...pathEntries(e, exe, path.posix));
    }
    out.push(...pathEntries(e, 'troth', path.posix));
  }
  return out;
}

function pathEntries(e: Environment, name: string, p: typeof path.posix): string[] {
  const raw = e.env['PATH'] ?? e.env['Path'] ?? '';
  const sep = p === path.win32 ? ';' : ':';
  return raw
    .split(sep)
    .map((d) => d.trim().replace(/^"|"$/g, ''))
    .filter((d) => d !== '' && p.isAbsolute(d))
    .map((d) => p.join(d, name));
}

export interface Found {
  path: string;
  source: 'setting' | 'bundled' | 'default';
  /** troth-editor, which is started as it is; Troth itself is started as `troth editor`. */
  helper: boolean;
}

const HELPER = 'troth-editor';

/** Whether a program is troth-editor, by its name. */
export function isHelper(file: string): boolean {
  return path.win32.basename(file).toLowerCase().startsWith(HELPER);
}

/**
 * Where the extension keeps troth-editor for a system, as
 * editors/helper/build.go lays it out: bin/<system>-<processor>/. Undefined
 * for a system it is not built for.
 */
export function bundledHelper(extensionRoot: string, platform: NodeJS.Platform, arch: string): string | undefined {
  const system = { win32: 'windows', darwin: 'darwin', linux: 'linux' }[platform as string];
  const processor = { x64: 'amd64', arm64: 'arm64' }[arch];
  if (!system || !processor) return undefined;
  return path.join(extensionRoot, 'bin', `${system}-${processor}`, system === 'windows' ? HELPER + '.exe' : HELPER);
}

export interface NotFound {
  path: undefined;
  /** Set when the user's setting names something that is not there. */
  badSetting?: string;
}

/**
 * Chooses the executable: the user-level setting if set (it must be absolute
 * and exist; no fallback past a bad setting, so a typo is not hidden), else
 * the extension's own troth-editor (`bundled`, from bundledHelper), else the
 * first default location that exists.
 *
 * In WSL an installed Windows Troth comes before the extension's own: the
 * Linux troth-editor cannot reach a Troth that runs on Windows, the Windows
 * program started through interop can.
 */
export function findExecutable(
  settings: SettingsReader,
  e: Environment,
  probe: Probe,
  extra?: Parameters<typeof defaultCandidates>[1],
  bundled?: string,
): Found | NotFound {
  const set = userPathSetting(settings);
  if (set !== '') {
    const abs = e.platform === 'win32' ? path.win32.isAbsolute(set) : path.posix.isAbsolute(set);
    if (abs && probe.exists(set)) return { path: set, source: 'setting', helper: isHelper(set) };
    return { path: undefined, badSetting: set };
  }
  const installed = defaultCandidates(e, extra).find((c) => probe.exists(c));
  if (isWsl(e) && installed) return { path: installed, source: 'default', helper: false };
  if (bundled && probe.exists(bundled)) return { path: bundled, source: 'bundled', helper: true };
  if (installed) return { path: installed, source: 'default', helper: false };
  return { path: undefined };
}

/**
 * Environment for the proxy. From WSL, WSLENV carries WSL_DISTRO_NAME across
 * interop (as WSL_DISTRO_NAME/u) so the Windows proxy learns the distribution.
 */
export function proxyEnv(e: Environment): Record<string, string | undefined> {
  const env = { ...e.env };
  if (isWsl(e)) {
    const parts = (env['WSLENV'] ?? '').split(':').filter((s) => s !== '');
    if (!parts.some((s) => s.split('/')[0] === 'WSL_DISTRO_NAME')) parts.push('WSL_DISTRO_NAME/u');
    env['WSLENV'] = parts.join(':');
  }
  return env;
}

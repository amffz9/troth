// Sending .troth/scope.toml with troth/rules: the content as saved, null when
// there is no file. A folder's content is sent again only when it differs from
// what was last sent (compared by digest) or when forced (a new session, or
// Troth reporting rules-unknown).

import { createHash } from 'node:crypto';

/** The server reads at most 256 KiB; anything longer is cut one byte past it so it is refused there. */
export const MAX_RULES_BYTES = 256 * 1024;

export interface RulesIO {
  /** Returns the saved text, or null when the folder has no rule file. */
  read(rootUri: string): Promise<Uint8Array | null>;
  send(rootUri: string, text: string | null): void;
}

export function digestOf(text: string | null): string {
  return text === null ? 'none' : 'sha256:' + createHash('sha256').update(text, 'utf8').digest('hex');
}

export function decodeRules(bytes: Uint8Array | null): string | null {
  if (bytes === null) return null;
  const cut = bytes.length > MAX_RULES_BYTES ? bytes.subarray(0, MAX_RULES_BYTES + 1) : bytes;
  let text = new TextDecoder('utf-8').decode(cut);
  if (text.charCodeAt(0) === 0xfeff) text = text.slice(1);
  return text;
}

export class RulesSync {
  private readonly sent = new Map<string, string>();

  private readonly io: RulesIO;

  constructor(io: RulesIO) {
    this.io = io;
  }

  /** Forget what was sent; the next sync sends everything (a new server session). */
  reset(): void {
    this.sent.clear();
  }

  forget(rootUri: string): void {
    this.sent.delete(rootUri);
  }

  /** Reads and sends one folder's rules. Returns true when something was sent. */
  async sync(rootUri: string, force = false): Promise<boolean> {
    let bytes: Uint8Array | null;
    try {
      bytes = await this.io.read(rootUri);
    } catch {
      bytes = null; // an unreadable file is reported as absent; the server then says so in its state
    }
    const text = decodeRules(bytes);
    const digest = digestOf(text);
    if (!force && this.sent.get(rootUri) === digest) return false;
    this.sent.set(rootUri, digest);
    this.io.send(rootUri, text);
    return true;
  }

  async syncAll(rootUris: readonly string[], force = false): Promise<void> {
    for (const r of rootUris) await this.sync(r, force);
  }
}

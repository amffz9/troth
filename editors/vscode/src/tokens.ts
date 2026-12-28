// Reads the answer to textDocument/semanticTokens/full. Nothing here imports
// vscode, so the unit tests can use it.

export interface Token {
  line: number;
  start: number;
  length: number;
  type: string;
}

/** Five numbers for each token; the places count from the token before. */
export function decodeTokens(data: readonly number[], types: readonly string[]): Token[] {
  const tokens: Token[] = [];
  let line = 0;
  let start = 0;
  for (let i = 0; i + 4 < data.length; i += 5) {
    if (data[i]! > 0) start = 0;
    line += data[i]!;
    start += data[i + 1]!;
    tokens.push({ line, start, length: data[i + 2]!, type: types[data[i + 3]!] ?? '' });
  }
  return tokens;
}

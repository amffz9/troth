// What a person gives an assistant so that it can start Troth's MCP side: the
// program and its arguments, as the program itself says them (MCPState.command).
// The program's path stays on this machine; it is shown and copied, never sent.

/**
 * The words of a command line. A word with anything a shell could read as more
 * than text, such as a space or an &, is put in quotes.
 */
const asCommandLine = (words: string[]) =>
  words.map((word) => (/^[\w.:\\/-]+$/.test(word) ? word : `"${word.replace(/"/g, '\\"')}"`)).join(" ");

/** One line for a terminal, which adds Troth to Claude Code. */
export const claudeCodeCommand = (command: string[]) => `claude mcp add troth -- ${asCommandLine(command)}`;

/** The entry for an assistant that reads an mcpServers file. */
export function mcpServersEntry(command: string[]): string {
  const [program, ...args] = command;
  return JSON.stringify({ mcpServers: { troth: { command: program, args } } }, null, 2);
}

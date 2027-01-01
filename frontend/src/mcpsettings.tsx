// The settings section "AI assistants (MCP)": the switch, the databases
// approved one by one, and the assistants connected now. What each state
// means, and every refusal, comes from the program (internal/mcp).
import { useState } from "preact/hooks";
import { DatabasePicker } from "./databasepicker";
import { Choice, Group } from "./formfields";
import { approveMCP, endMCPSession, revokeMCP, setMCPEnabled } from "./mcpActions";
import { claudeCodeCommand, mcpServersEntry } from "./mcpsetup";
import { say } from "./messages";
import type { State } from "./store";
import { hhmm } from "./text";
import type { ConnectionView, EditorTarget, MCPDatabase, MCPSession, MCPState } from "./types";
import { Btn, copyText, T } from "./ui";
import { counted } from "./words";

export function AssistantSettings(props: { mcp: State["mcp"]; conns: ConnectionView[] }) {
  const { view, error } = props.mcp;
  return (
    <Group title="AI assistants (MCP)" words="claude chatgpt copilot codex cursor llm agent share">
      <div class="assistants">
        {error ? (
          <p class="refusal" role="alert">
            <T text={error} />
          </p>
        ) : view ? (
          <Assistants view={view} conns={props.conns} />
        ) : (
          <p class="field-hint">Asking Troth what assistants may read…</p>
        )}
      </div>
    </Group>
  );
}

function Assistants(props: { view: MCPState; conns: ConnectionView[] }) {
  const { view } = props;
  return (
    <>
      {view.problem && (
        <p class="refusal" role="alert">
          <T text={view.problem} />
        </p>
      )}
      <Choice
        type="checkbox"
        id="mcp-enabled"
        label="Let AI assistants read database structure"
        explanation="An assistant that starts troth mcp then sees the names, columns, keys and definitions Troth holds of the databases approved below; never rows or SQL, and it cannot run anything. It can suggest a query, which waits at the top of this window until you open it; only you can run it."
        checked={view.enabled}
        onChange={(on) => void setMCPEnabled(on)}
      />
      <p class="field-hint" id="mcp-status" role="status">
        <StatusLine view={view} />
      </p>
      <h3 class="assistants-head">Saved database approvals</h3>
      <Approved databases={view.databases} enabled={view.enabled} />
      <Approve view={view} conns={props.conns} />
      <h3 class="assistants-head">Connected assistants</h3>
      <Sessions sessions={view.sessions} enabled={view.enabled} />
      {!!view.command?.length && <Setup command={view.command} />}
    </>
  );
}

/** What to give an assistant so that it starts this Troth, ready to copy. */
function Setup({ command }: { command: string[] }) {
  const copy = async (text: string, what: string) =>
    (await copyText(text))
      ? say(`Copied ${what}.`, { tone: "ok", about: "mcp-setup" })
      : say("Could not copy it.", { tone: "warn", about: "mcp-setup" });
  return (
    <>
      <h3 class="assistants-head">Set up an assistant</h3>
      <p class="field-hint">
        An assistant starts <T text={command[0]} /> itself. Run the command in a terminal, or put the entry
        into the assistant's settings file. Keep the program where it is: the assistant looks for it there.
      </p>
      <p class="assistants-setup">
        <Btn onClick={() => void copy(claudeCodeCommand(command), "the command for Claude Code")}>
          Copy the command for Claude Code
        </Btn>
        <Btn onClick={() => void copy(mcpServersEntry(command), "the mcpServers entry")}>
          Copy the mcpServers entry
        </Btn>
      </p>
    </>
  );
}

function StatusLine({ view }: { view: MCPState }) {
  if (!view.enabled)
    return (
      <>
        Off · No active sharing
        {view.stopped && (
          <span class="mcp-stop-reason">
            Since {hhmm(view.stopped.at)} · <T text={view.stopped.reason} />
          </span>
        )}
      </>
    );
  return view.connected ? (
    <>On: {counted(view.sessions.length, "assistant")} connected.</>
  ) : (
    <>On. No assistant is connected now.</>
  );
}

function Approved({ databases, enabled }: { databases: MCPDatabase[]; enabled: boolean }) {
  if (!databases.length)
    return <p class="field-hint">Approve databases individually here or from their menus.</p>;
  return (
    <ul class="assistants-list" aria-label="Saved database approvals">
      {databases.map((one) => {
        const about = `${one.connection} / ${one.name}`;
        return (
          <li key={one.profile + "\u0000" + one.database} class="assistants-row">
            <span class="assistants-name">
              <T text={one.connection} /> / <T text={one.name} />
            </span>
            <span class={"assistants-state" + (enabled && one.shared ? " shared" : "")}>
              {enabled && one.shared ? (
                "Sharing enabled"
              ) : !enabled && !one.identityChanged ? (
                "Saved · Applies when MCP is on"
              ) : (
                <T text={one.problem} />
              )}
            </span>
            <span class="assistants-actions">
              {one.identityChanged && (
                <Btn about={about} onClick={() => void approveMCP(one.profile, one.database)}>
                  Approve again
                </Btn>
              )}
              <Btn about={about} onClick={() => void revokeMCP(one.profile, one.database)}>
                {enabled && one.shared ? "Stop sharing" : "Remove approval"}
              </Btn>
            </span>
          </li>
        );
      })}
    </ul>
  );
}

/** Chooses one more database to approve, among those the connections have. */
function Approve(props: { view: MCPState; conns: ConnectionView[] }) {
  const [chosen, setChosen] = useState<EditorTarget>();
  const approved = new Set(
    props.view.databases.filter((one) => !one.identityChanged).map((one) => keyOf(one.profile, one.database)),
  );
  const isApproved = (profile: string, database: string) => approved.has(keyOf(profile, database));
  // A connection stays when none of its databases is known yet, but goes when all are approved.
  const offered = props.conns
    .map((connection) => ({
      ...connection,
      databases: connection.databases?.filter((one) => !isApproved(connection.profile.id, one.id)) ?? null,
    }))
    .filter(({ databases }, at) => databases?.length || !props.conns[at].databases?.length);
  if (!offered.length) return null;
  const target = chosen && !isApproved(chosen.profile, chosen.database) ? chosen : undefined;
  return (
    <DatabasePicker
      id="mcp-approve"
      about="AI assistants"
      placeholder="Approve another database"
      target={target}
      conns={offered}
      onChange={setChosen}
      isSingle
    >
      {target && (
        <Btn
          id="mcp-approve-button"
          cls="primary"
          onClick={() => void approveMCP(target.profile, target.database)}
        >
          Approve
        </Btn>
      )}
    </DatabasePicker>
  );
}

const keyOf = (profile: string, database: string) => JSON.stringify([profile, database]);

function Sessions(props: { sessions: MCPSession[]; enabled: boolean }) {
  if (!props.sessions.length)
    return (
      <p class="field-hint">
        {props.enabled ? "None. An assistant connects when it starts troth mcp." : "None while MCP is off."}
      </p>
    );
  return (
    <table class="assistants-sessions">
      <thead>
        <tr>
          <th scope="col">Assistant</th>
          <th scope="col">Since</th>
          <th scope="col" class="number">
            Calls
          </th>
          <th scope="col">Last tool</th>
          <th scope="col" aria-label="Actions" />
        </tr>
      </thead>
      <tbody>
        {props.sessions.map((session) => (
          <tr key={session.id}>
            <td>
              <T text={session.client || "an assistant without a name"} />
              {session.clientVersion && (
                <span class="field-hint">
                  {" "}
                  <T text={session.clientVersion} />
                </span>
              )}
            </td>
            <td>{hhmm(session.since)}</td>
            <td class="number">{session.calls}</td>
            <td>
              {session.lastTool ? (
                <>
                  <T text={session.lastTool} />
                  {session.lastAt && <span class="field-hint"> at {hhmm(session.lastAt)}</span>}
                </>
              ) : (
                <span class="field-hint">none yet</span>
              )}
            </td>
            <td>
              <Btn about={session.client} onClick={() => void endMCPSession(session.id)}>
                End session
              </Btn>
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

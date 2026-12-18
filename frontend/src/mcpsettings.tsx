// The settings section "AI assistants (MCP)": the switch, the databases
// approved one by one, and the assistants connected now. What each state
// means, and every refusal, comes from the program (internal/mcp).
import { useState } from "preact/hooks";
import { Choice, Group, SelectField } from "./formfields";
import { approveMCP, endMCPSession, revokeMCP, setMCPEnabled } from "./mcpActions";
import type { State } from "./store";
import { hhmm, vis } from "./text";
import type { ConnectionView, MCPDatabase, MCPSession, MCPState } from "./types";
import { Btn, T } from "./ui";
import { counted } from "./words";

export function AssistantSettings(props: { mcp: State["mcp"]; conns: ConnectionView[] }) {
  const { view, error } = props.mcp;
  return (
    <Group title="AI assistants (MCP)">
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
        explanation="An assistant that starts troth mcp then sees the names, columns, keys and definitions Troth holds of the databases approved below; never rows or SQL, and it cannot run anything."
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

const NO_CHOICE = "";

/** Chooses one more database to approve, among those the connections list. */
function Approve(props: { view: MCPState; conns: ConnectionView[] }) {
  const [chosen, setChosen] = useState(NO_CHOICE);
  const approved = new Set(
    props.view.databases
      .filter((one) => !one.identityChanged)
      .map((one) => JSON.stringify([one.profile, one.database])),
  );
  const options = props.conns.flatMap((connection) =>
    (connection.databases ?? [])
      .map((database) => ({
        value: JSON.stringify([connection.profile.id, database.id]),
        label: vis(`${connection.profile.label} / ${database.name}`),
      }))
      .filter((option) => !approved.has(option.value)),
  );
  if (!options.length) return null;
  const value = options.some((option) => option.value === chosen) ? chosen : NO_CHOICE;
  const approve = () => {
    if (value === NO_CHOICE) return;
    const [profile, database] = JSON.parse(value) as [string, string];
    void approveMCP(profile, database);
  };
  return (
    <div class="assistants-approve">
      <SelectField
        id="mcp-approve"
        label="Approve another database"
        value={value}
        options={[{ value: NO_CHOICE, label: "Choose a database" }, ...options]}
        onChange={setChosen}
      />
      <Btn id="mcp-approve-button" disabled={value === NO_CHOICE} onClick={approve}>
        Approve
      </Btn>
    </div>
  );
}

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

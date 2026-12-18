// The settings of the window. Each takes effect at once and is remembered.
import { EditorSettings } from "./editorsettings";
import { Choice, Group, Segments } from "./formfields";
import { AssistantSettings } from "./mcpsettings";
import { setKeepsQueries } from "./savedQueries";
import { densities, setSetting, themes } from "./settings";
import type { State } from "./store";

export function SettingsPage(props: { appState: State }) {
  const { settings, keepsQueries } = props.appState;
  return (
    <div class="page">
      <Group title="Appearance">
        <Segments
          name="theme"
          label="Theme"
          value={settings.theme}
          options={themes}
          onChange={(theme) => setSetting("theme", theme)}
        />
        <Segments
          name="density"
          label="Row height in the explorer"
          value={settings.density}
          options={densities}
          onChange={(density) => setSetting("density", density)}
        />
      </Group>
      <Group title="Explorer">
        <div class="choices">
          <Choice
            type="checkbox"
            label="Group objects by kind"
            checked={settings.groupByKind}
            onChange={(groupByKind) => setSetting("groupByKind", groupByKind)}
          />
        </div>
      </Group>
      <Group title="SQL text">
        <Choice
          type="checkbox"
          label="Wrap long lines"
          checked={settings.wrapSource}
          onChange={(wrapSource) => setSetting("wrapSource", wrapSource)}
        />
      </Group>
      <Group title="Queries">
        <div class="choices">
          <Choice
            type="checkbox"
            label="Write names with their database, such as Database.schema.Table"
            explanation="In suggestions, and in the queries that Troth writes, where the engine of the connection can name another database."
            checked={settings.fullNames}
            onChange={(fullNames) => setSetting("fullNames", fullNames)}
          />
          {props.appState.queryRestoreFailed ? (
            <p role="status">
              Troth could not read query history. Saving is paused until restart. Copy any new queries you
              need to keep.
            </p>
          ) : (
            <Choice
              type="checkbox"
              label="Keep the texts of queries on disk"
              explanation="So that they are there again after a restart. Turn it off if a text can hold a secret: what is kept is then deleted."
              checked={keepsQueries}
              onChange={setKeepsQueries}
            />
          )}
        </div>
      </Group>
      <AssistantSettings mcp={props.appState.mcp} conns={props.appState.conns} />
      <EditorSettings editors={props.appState.editors} conns={props.appState.conns} />
    </div>
  );
}

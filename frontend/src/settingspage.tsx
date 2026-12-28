// The settings of the window. Each takes effect at once and is remembered.
import { AboutSettings } from "./aboutsettings";
import { EditorSettings } from "./editorsettings";
import { Choice, Group, Segments } from "./formfields";
import { Icon, type IconName } from "./icons";
import { AssistantSettings } from "./mcpsettings";
import { setKeepsQueries } from "./savedQueries";
import { densities, setSetting, themes } from "./settings";
import type { State } from "./store";
import { ABOUT_SECTION } from "./windowactions";
import "./styles/settings.css";

const sections: Array<{ id: string; label: string; icon: IconName }> = [
  { id: "settings-appearance", label: "Appearance", icon: "gear" },
  { id: "settings-queries", label: "Queries", icon: "query" },
  { id: "settings-assistants", label: "Assistants", icon: "database" },
  { id: "settings-editors", label: "Editors", icon: "plug" },
  { id: ABOUT_SECTION, label: "About", icon: "info" },
];

export function SettingsPage(props: { appState: State }) {
  const { settings, keepsQueries } = props.appState;
  return (
    <div class="page settings-page">
      <nav class="settings-nav" aria-label="Settings sections">
        {sections.map(({ id, label, icon }) => (
          <a
            key={id}
            class="btn"
            href={`#${id}`}
            onClick={(event) => {
              event.preventDefault();
              const section = document.getElementById(id);
              section?.focus({ preventScroll: true });
              section?.scrollIntoView({ block: "start" });
            }}
          >
            <Icon name={icon} />
            {label}
          </a>
        ))}
      </nav>
      <section id="settings-appearance" aria-label="Appearance" tabIndex={-1}>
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
            label="Interface spacing"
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
      </section>
      <section id="settings-queries" aria-label="Queries" tabIndex={-1}>
        <Group title="Query editor">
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
      </section>
      <section id="settings-assistants" aria-label="Assistants" tabIndex={-1}>
        <AssistantSettings mcp={props.appState.mcp} conns={props.appState.conns} />
      </section>
      <section id="settings-editors" aria-label="Editors" tabIndex={-1}>
        <EditorSettings editors={props.appState.editors} conns={props.appState.conns} />
      </section>
      <section id={ABOUT_SECTION} aria-label="About" tabIndex={-1}>
        <AboutSettings
          info={props.appState.info}
          update={props.appState.update}
          checksDaily={settings.checkUpdates}
        />
      </section>
    </div>
  );
}

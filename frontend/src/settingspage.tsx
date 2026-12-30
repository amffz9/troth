// The settings of the window. Each takes effect at once and is remembered.
import type { ComponentChildren } from "preact";
import { useRef } from "preact/hooks";
import { AboutSettings } from "./aboutsettings";
import { EditorSettings } from "./editorsettings";
import { Choice, Group, Segments } from "./formfields";
import { Icon, type IconName } from "./icons";
import { AssistantSettings } from "./mcpsettings";
import { setKeepsQueries } from "./savedQueries";
import { defaultSettings, densities, setSetting, themes, type Settings } from "./settings";
import { SettingsSearch } from "./settingssearch";
import type { State } from "./store";
import { Btn } from "./ui";
import { ABOUT_SECTION, showSettings } from "./windowactions";
import "./styles/settings.css";

const sections: Array<{ id: string; label: string; icon: IconName }> = [
  { id: "settings-appearance", label: "Appearance", icon: "gear" },
  { id: "settings-queries", label: "Queries", icon: "query" },
  { id: "settings-assistants", label: "Assistants", icon: "database" },
  { id: "settings-editors", label: "Editors", icon: "plug" },
  { id: ABOUT_SECTION, label: "About", icon: "info" },
];

/** How Troth comes, in the words the page has for it: "Same as the system", "on". */
function standardWords(name: keyof Settings): string {
  const standard = defaultSettings[name];
  if (typeof standard === "boolean") return standard ? "on" : "off";
  return [...themes, ...densities].find(({ value }) => value === standard)?.label ?? standard;
}

/** A setting with, once it differs from how Troth comes, the way back to that. */
function Setting(props: {
  name: keyof Settings;
  about: string;
  settings: Settings;
  children: ComponentChildren;
}) {
  const { name } = props;
  return (
    <div class="setting">
      {props.children}
      {props.settings[name] !== defaultSettings[name] && (
        <Btn
          about={props.about}
          title="How Troth comes"
          onClick={() => setSetting(name, defaultSettings[name])}
        >
          {`Reset to ${standardWords(name)}`}
        </Btn>
      )}
    </div>
  );
}

export function SettingsPage(props: { appState: State }) {
  const { settings, keepsQueries } = props.appState;
  const page = useRef<HTMLDivElement>(null);
  return (
    <div class="page settings-page" ref={page}>
      <SettingsSearch page={page} sought={props.appState.settingsSearch} />
      <nav class="settings-nav" aria-label="Settings sections">
        {sections.map(({ id, label, icon }) => (
          <a
            key={id}
            class="btn"
            href={`#${id}`}
            onClick={(event) => {
              event.preventDefault();
              showSettings(() => document.getElementById(id));
            }}
          >
            <Icon name={icon} />
            {label}
          </a>
        ))}
      </nav>
      <section id="settings-appearance" aria-label="Appearance" tabIndex={-1}>
        <Group title="Appearance" words="dark light mode colour color theme size row height display">
          <Setting name="theme" about="Theme" settings={settings}>
            <Segments
              name="theme"
              label="Theme"
              value={settings.theme}
              options={themes}
              onChange={(theme) => setSetting("theme", theme)}
            />
          </Setting>
          <Setting name="density" about="Interface spacing" settings={settings}>
            <Segments
              name="density"
              label="Interface spacing"
              value={settings.density}
              options={densities}
              onChange={(density) => setSetting("density", density)}
            />
          </Setting>
        </Group>
        <Group title="Explorer" words="tree sidebar folders">
          <Setting name="groupByKind" about="Group objects by kind" settings={settings}>
            <Choice
              type="checkbox"
              label="Group objects by kind"
              explanation="Tables, views and procedures of a schema each stand under a row of their own. Without it they stand together, by name."
              checked={settings.groupByKind}
              onChange={(groupByKind) => setSetting("groupByKind", groupByKind)}
            />
          </Setting>
        </Group>
      </section>
      <section id="settings-queries" aria-label="Queries" tabIndex={-1}>
        <Group title="Query editor" words="word wrap line sql">
          <Setting name="wrapSource" about="Wrap long lines" settings={settings}>
            <Choice
              type="checkbox"
              label="Wrap long lines"
              explanation="A long line of SQL goes on below itself instead of beyond the edge, in queries and definitions."
              checked={settings.wrapSource}
              onChange={(wrapSource) => setSetting("wrapSource", wrapSource)}
            />
          </Setting>
        </Group>
        <Group title="Queries" words="full qualified names history save remember privacy">
          <div class="choices">
            <Setting name="fullNames" about="Write names with their database" settings={settings}>
              <Choice
                type="checkbox"
                label="Write names with their database, such as Database.schema.Table"
                explanation="In suggestions, and in the queries that Troth writes, where the engine of the connection can name another database."
                checked={settings.fullNames}
                onChange={(fullNames) => setSetting("fullNames", fullNames)}
              />
            </Setting>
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
        <Group title="Without the window" words="background service daemon tray close quit exit keep running">
          <Setting name="staysRunning" about="Keep running for editors and assistants" settings={settings}>
            <Choice
              type="checkbox"
              label="Keep running for editors and assistants when the window closes"
              explanation="Connections stay open, and queries end. An icon in the system's notification area opens the window again or quits Troth. Troth ends by itself two minutes after the last editor or assistant has gone."
              checked={settings.staysRunning}
              onChange={(staysRunning) => setSetting("staysRunning", staysRunning)}
            />
          </Setting>
        </Group>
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

// The settings of the window. Each takes effect at once and is remembered.
import { Choice, Group, Segments } from "./formfields";
import { densities, setSetting, themes } from "./settings";
import type { State } from "./store";

export function SettingsPage(props: { appState: State }) {
  const { settings } = props.appState;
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
          <Choice
            type="checkbox"
            label="Show the word “dev” too"
            explanation="Live, staging and not set always show theirs."
            checked={settings.showDev}
            onChange={(showDev) => setSetting("showDev", showDev)}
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
    </div>
  );
}

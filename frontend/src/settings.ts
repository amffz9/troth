// The window's own settings. They change how things look and nothing else, so
// they are kept in the web view and not sent to the program.
import { setWindowTheme } from "./bridge";
import { changed, state } from "./store";
import { load, save } from "./storage";

export type Theme = "system" | "light" | "dark";
export type Density = "compact" | "roomy";

export interface Settings {
  theme: Theme;
  /** Height of a row in the explorer. */
  density: Density;
  /** Whether a schema's objects stand under Tables, Views and so on. */
  groupByKind: boolean;
  /** Whether long lines of SQL are wrapped. */
  wrapSource: boolean;
  /** Whether a query names every table in full: Database.schema.Table. */
  fullNames: boolean;
  /** Asks the releases page once a day whether a newer Troth exists. */
  checkUpdates: boolean;
  /** Troth goes on without its window while an editor or an assistant uses it (background.go). */
  staysRunning: boolean;
}

/** The choices of a setting that has more than two, in the order they are offered. */
export const themes: Array<{ value: Theme; label: string }> = [
  { value: "system", label: "Same as the system" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];
export const densities: Array<{ value: Density; label: string }> = [
  { value: "compact", label: "Compact" },
  { value: "roomy", label: "Roomy" },
];

export const defaultSettings: Settings = {
  theme: "system",
  density: "roomy",
  groupByKind: true,
  wrapSource: false,
  fullNames: false,
  checkUpdates: true,
  staysRunning: true,
};

const STORED_AS = "settings";

/** Reads the settings kept from the last time. Anything that is not a known choice is left out. */
export function restoreSettings() {
  const stored = load(STORED_AS) as Partial<Record<keyof Settings, unknown>> | null;
  const settings = { ...defaultSettings };
  if (stored && typeof stored === "object") {
    settings.theme = oneOf(themes, stored.theme) ?? settings.theme;
    settings.density = oneOf(densities, stored.density) ?? settings.density;
    if (typeof stored.groupByKind === "boolean") settings.groupByKind = stored.groupByKind;
    if (typeof stored.wrapSource === "boolean") settings.wrapSource = stored.wrapSource;
    if (typeof stored.fullNames === "boolean") settings.fullNames = stored.fullNames;
    if (typeof stored.checkUpdates === "boolean") settings.checkUpdates = stored.checkUpdates;
    if (typeof stored.staysRunning === "boolean") settings.staysRunning = stored.staysRunning;
  }
  state.settings = settings;
  showTheme();
}

const oneOf = <T>(choices: Array<{ value: T }>, stored: unknown): T | undefined =>
  choices.find((choice) => choice.value === stored)?.value;

export function setSetting<K extends keyof Settings>(name: K, value: Settings[K]) {
  state.settings = { ...state.settings, [name]: value };
  save(STORED_AS, state.settings);
  showTheme(name === "theme");
  changed();
}

/** Puts the chosen theme on the root element, where theme.css reads it. */
function showTheme(native = true) {
  const { theme } = state.settings;
  if (native) setWindowTheme(theme);
  const root = document.documentElement;
  root.dataset.density = state.settings.density;
  if (theme === "system") delete root.dataset.theme;
  else root.dataset.theme = theme;
}

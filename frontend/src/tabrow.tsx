// The second row above the page: what is open in this place, and at the end
// the ways to look at the open object.
import { useRef } from "preact/hooks";
import { useOverflow } from "./fits";
import { Icon } from "./icons";
import { openMenuFor, openMenuUnder } from "./menu";
import { isGenerated, showView } from "./objectActions";
import { activate, closeTab, goToNextTab, keepTab, placeOfTab, tabsIn } from "./opentabs";
import { goStep } from "./reopen";
import { moveInRow } from "./rowkeys";
import { isTrouble } from "./states";
import { activeTab, formerName, type ObjectTab, type ObjectViewName, type State, type Tab } from "./store";
import { quoteName, vis } from "./text";
import { stepTarget } from "./trail";
import { tabMenu } from "./tabmenu";
import { tabIcon, tabInFull, tabName, tabState } from "./tabtext";
import { IconButton, T } from "./ui";

export function TabRow(props: { appState: State }) {
  const row = useRef<HTMLDivElement>(null);
  const tab = activeTab();
  const tabs = tab ? tabsIn(placeOfTab(tab)) : [];
  const overflows = useOverflow(row, props.appState.active);
  return (
    <div class="tab-row">
      <Steps />
      <div
        ref={row}
        class="tabs"
        role="tablist"
        aria-label="Open here"
        onKeyDown={(event) => {
          if (event.key !== "ArrowRight" && event.key !== "ArrowLeft") return;
          goToNextTab(event.key === "ArrowRight" ? 1 : -1);
          event.preventDefault();
        }}
      >
        {tabs.map((open) => (
          <TabButton key={open.id} tab={open} isActive={open === tab} />
        ))}
      </div>
      {overflows && (
        <IconButton
          icon="down"
          label="All tabs here"
          onClick={(event) =>
            openMenuUnder(event.currentTarget, {
              groups: [
                tabs.map((open) => ({
                  label: tabName(open),
                  choice: "radio" as const,
                  on: open === tab,
                  run: () => activate(open.id),
                })),
              ],
            })
          }
        />
      )}
      {tab?.kind === "object" && <Views tab={tab} />}
    </div>
  );
}

function Steps() {
  return (
    <div class="steps">
      {([-1, 1] as const).map((direction) => {
        const target = stepTarget(direction);
        const word = direction < 0 ? "Back" : "Forward";
        return (
          <IconButton
            key={word}
            id={word.toLowerCase()}
            icon={direction < 0 ? "back" : "forward"}
            label={target ? `${word} to ${tabInFull(target)}` : word}
            keys={direction < 0 ? "Alt+Left" : "Alt+Right"}
            disabled={!target}
            onClick={() => goStep(direction)}
          />
        );
      })}
    </div>
  );
}

function TabButton(props: { tab: Tab; isActive: boolean }) {
  const { tab, isActive } = props;
  const isPreview = tab.kind === "object" && tab.isPreview;
  const former = tab.kind === "object" ? formerName(tab) : undefined;
  const state = tabState(tab);
  const name = tabInFull(tab);
  return (
    <div class={"tab" + (isActive ? " on" : "") + (isPreview ? " preview" : "")}>
      <button
        type="button"
        role="tab"
        id={tabDomId(tab)}
        aria-controls="panel"
        aria-selected={isActive}
        tabIndex={isActive ? 0 : -1}
        title={name + (isPreview ? ". A preview: the next one you open takes its place" : "")}
        onClick={() => activate(tab.id)}
        onDblClick={() => keepTab(tab)}
        onAuxClick={(event) => event.button === 1 && closeTab(tab)}
        onContextMenu={(event) => openMenuFor(event, tabMenu(tab))}
      >
        <Icon name={tabIcon(tab)} />
        <span class="tab-name">
          {tab.kind === "object" && tab.schema && (
            <span class="schema">
              <T text={quoteName(tab.schema)} />.
            </span>
          )}
          <T text={tab.kind === "object" ? quoteName(tab.name) : tabName(tab)} />
        </span>
        {former && (
          <span class="quiet">
            was <T text={former} />
          </span>
        )}
        {state && isTrouble(state) && <span class={`word t-${state.tone}`}>{vis(state.word)}</span>}
      </button>
      <IconButton icon="close" label={`Close ${name}`} tab={-1} onClick={() => closeTab(tab)} />
    </div>
  );
}

// Element ids of tab buttons, by which the panel names the tab it shows. The
// tab objects are the keys, so a tab keeps its id when a save renames it.
const domIds = new WeakMap<Tab, string>();
let tabsSeen = 0;

export function tabDomId(tab: Tab): string {
  let id = domIds.get(tab);
  if (!id) {
    id = `tab-${++tabsSeen}`;
    domIds.set(tab, id);
  }
  return id;
}

/** The views an object has. One that has only one shows no choice. */
export function viewsOf(tab: ObjectTab): Array<[ObjectViewName, string]> {
  const source: [ObjectViewName, string] = ["source", isGenerated(tab) ? "Generated DDL" : "Definition"];
  switch (tab.key.class) {
    case "table":
      return [["structure", "Structure"], source, ["neighbours", "Neighbours"]];
    case "db-trigger":
      return [source];
    default:
      return [["structure", "Structure"], source];
  }
}

function Views(props: { tab: ObjectTab }) {
  const { tab } = props;
  const views = viewsOf(tab);
  if (views.length < 2) return null;
  const at = views.findIndex(([view]) => view === tab.sub);
  return (
    <div
      class="views"
      role="radiogroup"
      aria-label="Views of this object"
      onKeyDown={(event) => {
        const to = moveInRow(event.key, at, views.length);
        if (to === undefined) return;
        (event.currentTarget.children[to] as HTMLElement).focus();
        void showView(tab, views[to][0]);
        event.preventDefault();
      }}
    >
      {views.map(([view, label]) => (
        <button
          key={view}
          type="button"
          role="radio"
          aria-checked={view === tab.sub}
          tabIndex={view === tab.sub ? 0 : -1}
          onClick={() => void showView(tab, view)}
        >
          {label}
        </button>
      ))}
    </div>
  );
}

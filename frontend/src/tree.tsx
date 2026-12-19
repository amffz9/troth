// The explorer: connections, databases, schemas, kinds and objects in one
// virtualised list. It always shows which row is open on the right.
import { changed, state, type State } from "./store";
import { CONNECTIONS } from "./heldViews";
import { rowDomId } from "./domids";
import { openMenuFor, openMenuUnder } from "./menu";
import { rowMenu } from "./explorermenu";
import { closeFilter, focusTree } from "./windowactions";
import { rowHeight } from "./layout";
import { newConnection } from "./connectionActions";
import { handleTreeKey } from "./treekeys";
import { currentRows, openRow, select } from "./treestate";
import { filterText, rowsAround } from "./treerows";
import { TreeFoot } from "./treefoot";
import { RowView } from "./treerow";
import { Icon } from "./icons";
import { trothMenu } from "./trothmenu";
import { OutdatedBand } from "./bands";
import { Btn, IconButton, T } from "./ui";
import { VList } from "./vlist";
import { shownKeys } from "./words";

export function Explorer(props: { appState: State }) {
  const { appState } = props;
  const rows = currentRows();
  const selected = rows.findIndex((row) => row.node === appState.selected);
  const opened = openRow(rows);
  const draw = (index: number) => (
    <RowView
      row={rows[index]}
      appState={appState}
      isSelected={index === selected}
      opened={opened?.index === index ? (opened.isInside ? "inside" : "itself") : undefined}
    />
  );
  return (
    <aside class="explorer" aria-label="Explorer">
      <ExplorerHead appState={appState} />
      <OutdatedBand view={CONNECTIONS} />
      {appState.filter && (
        <p class="filter-note">
          Looks only at names that are read. Search ({shownKeys("Ctrl+K")}) says what it covers.
        </p>
      )}
      {!rows.length && appState.started && <NoRows appState={appState} />}
      <VList
        id="tree"
        role="tree"
        label="Connections and databases"
        cls="tree"
        tabIndex={0}
        count={rows.length}
        rowH={rowHeight()}
        keyOf={(index) => rows[index].node}
        active={selected >= 0 ? rowDomId(rows[selected].node) : undefined}
        scrollTo={selected}
        render={draw}
        above={(index) => rowsAround(rows, index)}
        onKeyDown={(event) => handleTreeKey(event, rows, selected)}
        onContextMenu={(event) => {
          // Only the list itself ever has the focus, so the menu key means the selected row.
          const row = selected >= 0 ? document.getElementById(rowDomId(rows[selected].node)) : null;
          if (event.button === 2 || selected < 0) openMenuFor(event, trothMenu());
          else openMenuFor(event, rowMenu(rows[selected]), row ?? undefined);
        }}
        onFocus={() => {
          state.area = "tree";
          if (selected < 0 && rows.length) select(rows[0].node);
          else changed();
        }}
      />
      <TreeFoot
        appState={appState}
        row={rows[selected]}
        isOpen={opened?.index === selected && !opened.isInside}
      />
    </aside>
  );
}

function ExplorerHead(props: { appState: State }) {
  return (
    <div class="explorer-head">
      <IconButton
        id="troth-menu"
        icon="menu"
        label="Troth"
        onClick={(event) => openMenuUnder(event.currentTarget, trothMenu())}
      />
      <label class="filter">
        <Icon name="search" />
        <input
          id="filter"
          type="search"
          aria-label="Filter the names in the explorer"
          placeholder="Filter names"
          spellcheck={false}
          autocomplete="off"
          value={props.appState.filter}
          onInput={(event) => {
            state.filter = event.currentTarget.value;
            changed();
          }}
          onKeyDown={(event) => {
            if (event.key === "ArrowDown" || event.key === "Enter") focusTree();
            else if (event.key === "Escape") closeFilter();
            else return;
            event.preventDefault();
            event.stopPropagation();
          }}
        />
      </label>
      <IconButton icon="plus" label="New connection" keys="Ctrl+N" onClick={newConnection} />
    </div>
  );
}

function NoRows(props: { appState: State }) {
  if (!props.appState.conns.length)
    return (
      <div class="no-rows">
        <p>No connections yet.</p>
        <Btn onClick={newConnection}>New connection</Btn>
      </div>
    );
  return (
    <div class="no-rows">
      <p>
        No name that is read contains “<T text={filterText(props.appState)} />
        ”.
      </p>
      <Btn onClick={closeFilter}>Show everything</Btn>
    </div>
  );
}

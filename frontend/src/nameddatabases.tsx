// The databases named by hand: one field for each name, because a name can
// contain any character that would separate them.
import { Choice } from "./formfields";
import { vis } from "./text";
import type { ConnectionDraft } from "./connectionDraft";
import { useRef, useState } from "preact/hooks";
import { focusSoon } from "./focus";
import { Icon } from "./icons";
import { changed } from "./store";
import { Btn } from "./ui";

export function NamedDatabases(props: { names: string[] }) {
  const { names } = props;
  const list = useRef<HTMLDivElement>(null);
  const add = () => {
    names.push("");
    changed();
    focusSoon(() => [...(list.current?.querySelectorAll("input") ?? [])].at(-1));
  };
  const remove = (index: number) => {
    names.splice(index, 1);
    changed();
    focusSoon(() => list.current?.querySelector<HTMLElement>(".add"));
  };
  return (
    <div ref={list} class="named-databases">
      <p class="field-hint">
        If your login cannot list databases, enter their names here. Match case, spaces and commas exactly.
      </p>
      {names.map((name, index) => (
        <div key={index} class="named-database">
          <input
            value={name}
            aria-label={`Database name ${index + 1}`}
            autocomplete="off"
            spellcheck={false}
            onInput={(event) => {
              names[index] = event.currentTarget.value;
              changed();
            }}
          />
          <Btn onClick={() => remove(index)} about={`database name ${index + 1}`}>
            Remove
          </Btn>
          {name.trim() !== "" && name.trim() !== name && (
            <p class="field-hint">Begins or ends with a space. It is kept like that.</p>
          )}
        </div>
      ))}
      <Btn cls="add" onClick={add}>
        <Icon name="plus" /> Add a name
      </Btn>
    </div>
  );
}
export function DatabaseSelection({
  draft,
  known,
  set,
}: {
  draft: ConnectionDraft;
  known: readonly { id: string; name: string }[];
  set: (patch: Partial<ConnectionDraft>) => void;
}) {
  const [search, filter] = useState("");
  const selected = new Set(draft.namedDatabases.filter((n) => n.trim()));
  const term = search.trim().toLowerCase();
  const matches = known.filter((db) => db.name.toLowerCase().includes(term));
  const change = (names: string[], include: boolean) => {
    const group = new Set(names);
    set({
      namedDatabases: include
        ? [...draft.namedDatabases, ...names.filter((n) => !selected.has(n))]
        : draft.namedDatabases.filter((n) => !group.has(n)),
    });
  };
  const limited = draft.onlyLoadNamed;
  return (
    <>
      <Choice
        id="conn-only-named"
        type="checkbox"
        label="Only show and automatically load selected databases"
        checked={!!limited}
        onChange={(onlyLoadNamed) => set({ onlyLoadNamed })}
        explanation="Saving updates Explorer. SQL permissions, open tabs and AI assistant approvals stay unchanged."
      />
      {limited && (
        <>
          {known.length > 0 && (
            <div class="db-picker">
              <div class="db-filter">
                <Icon name="search" />
                <input
                  type="search"
                  onKeyDown={(e) => {
                    if (e.key === "Enter") e.preventDefault();
                  }}
                  placeholder="Filter databases"
                  aria-label="Filter databases"
                  value={search}
                  onInput={(e) => filter(e.currentTarget.value)}
                />
              </div>
              <div class="db-tools">
                <span role="status">{selected.size} selected</span>
                <Btn
                  disabled={!matches.length}
                  onClick={() =>
                    change(
                      matches.map((db) => db.name),
                      true,
                    )
                  }
                >
                  {term ? "Select matches" : "Select all"}
                </Btn>
                <Btn
                  disabled={!selected.size || (!!term && !matches.some((db) => selected.has(db.name)))}
                  onClick={() =>
                    term
                      ? change(
                          matches.map((db) => db.name),
                          false,
                        )
                      : change(
                          known.map((db) => db.name),
                          false,
                        )
                  }
                >
                  {term ? "Clear matches" : "Clear listed"}
                </Btn>
              </div>
              <div class="db-list" role="group" aria-label="Known databases">
                {matches.map((db) => (
                  <Choice
                    key={db.id}
                    type="checkbox"
                    id={"load-" + db.id}
                    label={vis(db.name)}
                    checked={selected.has(db.name)}
                    onChange={(include) => change([db.name], include)}
                  />
                ))}
                {!matches.length && <p class="field-hint">No matching databases.</p>}
              </div>
            </div>
          )}
          {!selected.size && (
            <p class="field-hint t-warn" role="status">
              {draft.showUnselected
                ? "No catalogs will load automatically."
                : "No databases will appear in Explorer."}{" "}
              {!known.length && "Connect to discover databases or add names below."}
            </p>
          )}
          <Choice
            type="checkbox"
            id="conn-show-unselected"
            label="Keep unselected databases visible in Explorer"
            checked={!!draft.showUnselected}
            onChange={(showUnselected) => set({ showUnselected })}
            explanation="Only selected catalogs will load automatically."
          />
        </>
      )}
      <details open={!known.length && (!!limited || draft.namedDatabases.length > 0)}>
        <summary>
          {limited ? "Edit selected names or add a missing database" : "Add databases missing from discovery"}
        </summary>
        <NamedDatabases names={draft.namedDatabases} />
      </details>
    </>
  );
}

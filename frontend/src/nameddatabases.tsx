// The databases named by hand: one field for each name, because a name can
// contain any character that would separate them.
import { useRef } from "preact/hooks";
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
        Only needed when the login cannot list databases. Each name is kept exactly as you type it, with its
        spaces and commas.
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

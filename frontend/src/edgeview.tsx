// Parts of a foreign key, as the structure and the neighbours show them.
import { openObject } from "./objectActions";
import { endWords } from "./states";
import { joinNames, qualifiedName, vis } from "./text";
import type { Edge, EdgeEnd } from "./types";
import { T } from "./ui";

/**
 * One end of a foreign key. A resolved end is a link to its table; any other
 * says why it is none (design §4.3), and is never shown as missing.
 */
export function EndView(props: { end: EdgeEnd; profile: string }) {
  const { end } = props;
  return (
    <>
      {end.state === "resolved" ? (
        <button
          type="button"
          class="link"
          title={`Open ${vis(qualifiedName(end.schema, end.name))}`}
          onClick={() => void openObject(props.profile, end.key, end.schema, end.name)}
        >
          <T text={qualifiedName(end.schema, end.name)} />
        </button>
      ) : (
        <b class="t-warn">{endText(end)}</b>
      )}{" "}
      <span class="quiet">
        (<T text={joinNames(end.columns)} />)
      </span>
    </>
  );
}

/** An end as text: its table, or why it leads to none that the window can open. */
export function endText(end: EdgeEnd): string {
  if (end.state === "resolved") return vis(qualifiedName(end.schema, end.name));
  const name = end.state === "outside-scope" && end.name ? ` ${qualifiedName(end.schema, end.name)}` : "";
  return vis(endWords[end.state] + name);
}

/** The name of a foreign key, what is unusual about it, and what the core says about one of its ends. */
export function KeyFacts(props: { edge: Edge; end: EdgeEnd }) {
  return (
    <>
      <T text={props.edge.name} cls="quiet key-name" /> <EdgeRules edge={props.edge} />{" "}
      <T text={props.end.reason} cls="quiet" />
    </>
  );
}

/** What is unusual about a foreign key: its rules, and whether the server enforces it. */
export function EdgeRules(props: { edge: Edge }) {
  const { edge } = props;
  const rule = (when: string, action: string) =>
    action && action !== "NO_ACTION" ? `${when} ${action.toLowerCase().replace("_", " ")}` : "";
  const rules = [
    { text: rule("on delete", edge.onDelete), tone: "quiet" },
    { text: rule("on update", edge.onUpdate), tone: "quiet" },
    { text: edge.disabled ? "disabled" : "", tone: "t-warn" },
    { text: edge.trusted ? "" : "not trusted", tone: "t-warn" },
  ].filter((one) => one.text);
  return (
    <>
      {rules.map((one, i) => (
        <span key={one.text} class={one.tone}>
          {i > 0 && <span class="quiet">, </span>}
          <T text={one.text} />
        </span>
      ))}
    </>
  );
}

// One end of a foreign key as text.
import { endWords } from "./states";
import { qualifiedName, quoteName, vis } from "./text";
import type { EdgeEnd } from "./types";

/** Its table, or why it leads to none that the window can open. */
export function endText(end: EdgeEnd): string {
  if (end.state === "resolved") return vis(qualifiedName(end.schema, end.name));
  const database = end.database ? quoteName(end.database) + "." : "";
  const name =
    end.state === "outside-scope" && end.name ? ` ${database}${qualifiedName(end.schema, end.name)}` : "";
  return vis(endWords[end.state] + name);
}

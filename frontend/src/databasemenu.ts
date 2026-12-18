// What can be done with a database.
import { disconnect, refreshServer } from "./connectionActions";
import { acceptStep, openOverview } from "./databaseActions";
import { openVerify } from "./lookupActions";
import type { Menu, MenuItem } from "./menu";
import { copyItem, copyMenu, detailsItem, accessItem, noRead, noServer, queryItem } from "./menuitems";
import { assistantsItem } from "./mcpActions";
import { loadNames } from "./nameActions";
import { newQuery } from "./queryActions";
import { bracketed } from "./sqlnames";
import { newTableItem } from "./changemenu";
import type { ConnectionView, DatabaseView } from "./types";

export function databaseMenu(connection: ConnectionView, database: DatabaseView): Menu {
  const { id, label } = connection.profile;
  const place = { profile: id, db: database.id };
  return {
    head: { title: database.name, place: label, readOnly: database.readOnly, tag: database.tag },
    groups: [
      [
        { label: "Open overview", keys: "Ctrl+Enter", run: () => openOverview(id, database.id) },
        ...reading(connection, database),
      ],
      [queryItem("New query", database, () => newQuery(place)), newTableItem(id, database.id)],
      [accessItem(place), assistantsItem(id, database)],
      [
        copyMenu(
          copyItem("Name", database.name, { keys: "Ctrl+C" }),
          copyItem("Name in brackets", bracketed(database.name)),
          copyItem("USE statement", `USE ${bracketed(database.name)};`),
        ),
        detailsItem(place),
      ],
    ],
  };
}

function reading(connection: ConnectionView, database: DatabaseView): MenuItem[] {
  const { id, label } = connection.profile;
  if (database.difference)
    return [
      { ...acceptStep(connection, database), off: noServer(id) },
      { label: `Disconnect ${label}`, off: noServer(id), run: () => void disconnect(id) },
    ];
  if (database.identity === "not-listed")
    return [{ label: "Read the server list again", off: noServer(id), run: () => void refreshServer(id) }];
  const off = noRead(database);
  return [
    {
      label: database.names.state === "not-loaded" ? "Read the names" : "Read the names again",
      keys: "F5",
      off,
      run: () => void loadNames(id, database.id),
    },
    { label: "Verify", off, run: () => void openVerify(id, database.id) },
  ];
}

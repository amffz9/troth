// What can be done with a database.
import { readAllDetails, stopReadingDetails } from "./allDetails";
import { disconnect, refreshServer } from "./connectionActions";
import { acceptStep, openOverview } from "./databaseActions";
import { openVerify } from "./lookupActions";
import type { Menu, MenuItem } from "./menu";
import { copyItem, copyMenu, detailsItem, accessItem, noRead, noServer, queryItem } from "./menuitems";
import { assistantsItem } from "./mcpActions";
import { loadNames } from "./nameActions";
import { newQuery } from "./queryActions";
import { identifier } from "./sqlnames";
import { newTableItem } from "./changemenu";
import type { ConnectionView, DatabaseView } from "./types";

export function databaseMenu(connection: ConnectionView, database: DatabaseView): Menu {
  const { id, label, engine = "sqlserver" } = connection.profile;
  const quoted = identifier(database.name, engine);
  const place = { profile: id, db: database.id };
  return {
    head: { title: database.name, place: label, readOnly: database.readOnly, tag: database.tag },
    groups: [
      [
        {
          label: "Open overview",
          icon: "database" as const,
          keys: "Ctrl+Enter",
          run: () => openOverview(id, database.id),
        },
        ...reading(connection, database),
      ],
      [queryItem("New query", database, () => newQuery(place)), newTableItem(id, database.id)],
      [accessItem(place), assistantsItem(id, database)],
      [
        copyMenu(
          copyItem("Name", database.name, { keys: "Ctrl+C" }),
          copyItem(engine === "sqlserver" ? "Name in brackets" : "Quoted name", quoted),
          ...(["sqlserver", "mysql"].includes(engine) ? [copyItem("USE statement", `USE ${quoted};`)] : []),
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
      icon: "refresh",
      label: database.names.state === "not-loaded" ? "Read the names" : "Read the names again",
      keys: "F5",
      off,
      run: () => void loadNames(id, database.id),
    },
    database.detailsLoad
      ? { label: "Stop reading details", icon: "stop", run: () => void stopReadingDetails(id, database.id) }
      : { label: "Read all details", icon: "refresh", off, run: () => void readAllDetails(id, database.id) },
    { label: "Verify", icon: "check" as const, off, run: () => void openVerify(id, database.id) },
  ];
}

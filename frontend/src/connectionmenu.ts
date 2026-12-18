// What can be done with a connection.
import {
  askToForgetQueries,
  connect,
  disconnect,
  duplicateConnection,
  editConnection,
  refreshServer,
} from "./connectionActions";
import { acceptAll } from "./databaseActions";
import type { Menu, MenuItem } from "./menu";
import { copyItem, copyMenu, detailsItem, accessItem, noContact } from "./menuitems";
import { connectionStep } from "./nextstep";
import { newQueryOn } from "./queryActions";
import { routeOf } from "./places";
import type { ConnectionView } from "./types";

export function connectionMenu(connection: ConnectionView): Menu {
  const { profile, transport, server } = connection;
  const isConnected = transport === "connected";
  const different = (connection.databases ?? []).filter((database) => database.difference);
  const fileBased = connection.engine?.fileBased;
  const route = routeOf(connection);
  return {
    head: {
      title: profile.label,
      place: route,
      readOnly: !profile.allowChanges,
      tag: profile.tag,
    },
    groups: [
      isConnected && different.length > 1
        ? [
            {
              label: `Accept all ${different.length} different databases`,
              off: noContact(),
              run: () => void acceptAll(connection, different),
            },
          ]
        : [],
      reaching(connection),
      [
        {
          label: "New query…",
          keys: "Ctrl+Q",
          off: isConnected ? noContact() : "It is not connected",
          run: () => newQueryOn(profile.id),
        },
      ],
      [
        { label: "Connection settings…", keys: "Alt+Enter", run: () => editConnection(profile.id) },
        { label: "Duplicate…", run: () => duplicateConnection(profile) },
        accessItem({ profile: profile.id }),
        { label: "Forget saved queries for this connection…", run: () => askToForgetQueries(profile.id) },
      ],
      [
        copyMenu(
          copyItem("Name", profile.label, { keys: "Ctrl+C" }),
          ...(fileBased
            ? [copyItem("File", route)]
            : [
                copyItem("Address", route),
                ...(profile.windowsAuth ? [] : [copyItem("Login", profile.user)]),
              ]),
          copyItem("Message of the server", connection.message),
          copyItem("Certificate SHA-256", server?.certSha256 || profile.pinnedCert, {
            off: "None is remembered yet",
          }),
        ),
        detailsItem({ profile: profile.id }),
      ],
      isConnected ? [{ label: "Disconnect", off: noContact(), run: () => void disconnect(profile.id) }] : [],
    ],
  };
}

/** What makes a connection work, or asks its server again. */
function reaching(connection: ConnectionView): MenuItem[] {
  const { transport, certificateChange } = connection;
  const { id } = connection.profile;
  const off = noContact();
  if (transport === "connected")
    return [{ label: "Read the server list again", keys: "F5", off, run: () => void refreshServer(id) }];
  if (transport === "connecting") return [];
  const step = connectionStep(connection);
  const again: MenuItem = { label: "Try again", off, run: () => void connect(id) };
  return [
    step ? { ...step, keys: "Enter" } : again,
    ...(transport === "login-refused" && step ? [again] : []),
    ...(transport === "certificate-refused" && !certificateChange
      ? [{ label: "Change how the certificate is checked…", run: () => editConnection(id) }]
      : []),
  ];
}

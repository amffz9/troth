// What can be done with a connection.
import {
  askToForgetQueries,
  connect,
  disconnect,
  duplicateConnection,
  editConnection,
  refreshServer,
} from "./connectionActions";
import { openAttention } from "./databaseActions";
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
      reaching(connection),
      [
        {
          label: "New query…",
          icon: "query" as const,
          keys: "Ctrl+Q",
          off: isConnected ? noContact() : "It is not connected",
          run: () => newQueryOn(profile.id),
        },
      ],
      [
        {
          label: "Connection settings…",
          icon: "gear" as const,
          keys: "Alt+Enter",
          run: () => editConnection(profile.id),
        },
        ...(!fileBased
          ? [
              {
                label: "Choose databases…",
                icon: "database" as const,
                run: () => editConnection(profile.id, "databases"),
              },
            ]
          : []),
        { label: "Duplicate…", icon: "copy" as const, run: () => duplicateConnection(profile) },
        accessItem({ profile: profile.id }),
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
      isConnected && different.length > 1
        ? [
            {
              label: `Review ${different.length} different databases…`,
              icon: "warn" as const,
              off: noContact(),
              run: () => openAttention(),
            },
          ]
        : [],
      [
        {
          label: "Forget saved queries for this connection…",
          icon: "trash" as const,
          run: () => askToForgetQueries(profile.id),
        },
      ],
      isConnected
        ? [
            {
              label: "Disconnect",
              icon: "plug" as const,
              off: noContact(),
              run: () => void disconnect(profile.id),
            },
          ]
        : [],
    ],
  };
}

/** What makes a connection work, or asks its server again. */
function reaching(connection: ConnectionView): MenuItem[] {
  const { transport, certificateChange } = connection;
  const { id } = connection.profile;
  const off = noContact();
  if (transport === "connected")
    return [
      {
        label: "Read the server list again",
        icon: "refresh" as const,
        keys: "F5",
        off,
        run: () => void refreshServer(id),
      },
    ];
  if (transport === "connecting") return [];
  const step = connectionStep(connection);
  const again: MenuItem = { label: "Try again", icon: "refresh" as const, off, run: () => void connect(id) };
  return [
    step ? { ...step, keys: "Enter" } : again,
    ...(transport === "login-refused" && step ? [again] : []),
    ...(transport === "certificate-refused" && !certificateChange
      ? [{ label: "Change how the certificate is checked…", run: () => editConnection(id) }]
      : []),
  ];
}

// The one next step for a thing that is not as it should be. The foot of the
// explorer, the band above a page and the page "What to look at" all offer the
// same one.
import { reviewCertificate } from "./certificateActions";
import { connect, editConnection, refreshServer } from "./connectionActions";
import { openChangedDatabases } from "./databaseActions";
import { loadNames } from "./nameActions";
import { state } from "./store";
import type { ConnectionView, DatabaseView } from "./types";

export interface Step {
  label: string;
  run: () => void;
}

export function connectionStep(connection: ConnectionView): Step | undefined {
  const { id } = connection.profile;
  if (state.contactLost !== undefined) return undefined;
  if (connection.certificateChange) return { label: "Review…", run: () => reviewCertificate(id) };
  switch (connection.transport) {
    case "connected":
    case "connecting":
      return undefined;
    case "login-refused":
      return { label: "Enter the password again…", run: () => editConnection(id, "password") };
    case "disconnected":
      return {
        label: connection.needsPassword ? "Connect…" : "Connect",
        run: () => void connect(id),
      };
    default:
      return { label: "Try again", run: () => void connect(id) };
  }
}

export function databaseStep(connection: ConnectionView, database: DatabaseView): Step | undefined {
  const { id } = connection.profile;
  if (state.contactLost !== undefined || database.opening) return undefined;
  if (connection.transport !== "connected") return connectionStep(connection);
  if (database.identity === "changed") return { label: "Compare…", run: () => openChangedDatabases(id) };
  if (database.identity === "not-listed")
    return { label: "Read the server list again", run: () => void refreshServer(id) };
  if (!database.read.allow) return undefined;
  const label = database.names.state === "not-loaded" ? "Read the names" : "Read the names again";
  return { label, run: () => void loadNames(id, database.id) };
}

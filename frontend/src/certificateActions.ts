// A changed server certificate (design §3.1). By default a connection remembers
// the certificate, and SQL Server without one of its own makes a new one at
// every start, so a restarted container is refused until the user accepts the
// new certificate. The tab keeps the two certificates as it showed them, and
// only that presented one is ever sent back: a certificate that changed behind
// the panel must be looked at first.
import { invoke } from "./bridge";
import type { ConnectionView } from "./types";
import { changed, conn, type ConnectionTab, isOpen, state } from "./store";
import { connectFromTab, editConnection } from "./connectionActions";
import { closeTab } from "./opentabs";
import { placeName } from "./places";
import { waitFor } from "./waits";
import { refetchConnections, refetchWarnings } from "./heldViews";

/** Opens the certificate panel in the connection's tab, or shows its newest content. */
export function reviewCertificate(profileId: string) {
  const change = conn(profileId)?.certificateChange;
  if (!change) return;
  editConnection(profileId);
  const tab = state.tabs.find((open) => open.id === state.active) as ConnectionTab;
  tab.certificate = { ...change };
  tab.error = undefined;
  changed();
}

/** Whether the server has presented another certificate, or none, since the panel showed one. */
export function certificateMovedOn(tab: ConnectionTab): boolean {
  const now = tab.profile ? conn(tab.profile)?.certificateChange : undefined;
  return tab.certificate?.presented !== now?.presented || tab.certificate?.remembered !== now?.remembered;
}

/** Accepts the certificate on screen and, only if that worked, connects. */
export async function acceptCertificate(tab: ConnectionTab) {
  const shown = tab.certificate;
  if (!tab.profile || !shown || certificateMovedOn(tab)) return;
  tab.busy = true;
  tab.error = undefined;
  changed();
  const place = { profile: tab.profile };
  const reply = await waitFor(
    `Accepting the certificate of ${placeName(place)}`,
    place,
    invoke<ConnectionView>("acceptCertificate", { profile: tab.profile, presented: shown.presented }),
  );
  // Accepting writes the log; a failed write shows only as a warning.
  await Promise.all([refetchConnections(), refetchWarnings()]);
  tab.busy = false;
  tab.error = reply.error;
  changed();
  if (reply.error || !isOpen(tab)) return;
  tab.certificate = undefined;
  tab.draft = { ...tab.draft, pinnedCert: shown.presented };
  await connectFromTab(tab);
}

export function closeCertificatePanel(tab: ConnectionTab) {
  closeTab(tab);
}

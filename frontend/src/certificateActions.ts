// A changed server certificate (design §3.1). By default a connection remembers
// the certificate, and SQL Server without one of its own makes a new one at
// every start, so a restarted container is refused until the user accepts the
// new certificate. The page keeps the two certificates as it showed them, and
// only that presented one is ever sent back: a certificate that changed behind
// the page must be looked at first.
import { invoke } from "./bridge";
import { connect } from "./connectionActions";
import { refetchConnections, refetchWarnings } from "./heldViews";
import { say } from "./messages";
import { activate, openTab } from "./opentabs";
import { placeName } from "./places";
import { type CertificateTab, changed, conn, state } from "./store";
import type { ConnectionView } from "./types";
import { waitFor } from "./waits";

/** Opens the page with the certificates as they are now. */
export function reviewCertificate(profileId: string) {
  const change = conn(profileId)?.certificateChange;
  if (!change) return;
  const id = "certificate:" + profileId;
  const open = state.tabs.find((tab) => tab.id === id) as CertificateTab | undefined;
  const fresh = { shown: { ...change }, error: undefined, isAccepted: false };
  if (open) {
    Object.assign(open, fresh);
    activate(id);
  } else openTab({ id, kind: "certificate", profile: profileId, busy: false, ...fresh });
}

/** Whether the server has presented another certificate, or none, since the page showed one. */
export function certificateMovedOn({ profile, shown }: CertificateTab): boolean {
  const now = conn(profile)?.certificateChange;
  return shown.presented !== now?.presented || shown.remembered !== now.remembered;
}

/** Accepts the certificate on screen and, only if that worked, connects. */
export async function acceptCertificate(tab: CertificateTab) {
  if (tab.busy || certificateMovedOn(tab)) return;
  tab.busy = true;
  tab.error = undefined;
  changed();
  const { profile } = tab;
  const { presented } = tab.shown;
  const place = { profile };
  const reply = await waitFor(
    `Accepting the certificate of ${placeName(place)}`,
    place,
    invoke<ConnectionView>("acceptCertificate", { profile, presented }),
  );
  // Accepting writes the log; a failed write shows only as a warning.
  await Promise.all([refetchConnections(), refetchWarnings()]);
  tab.busy = false;
  tab.error = reply.error;
  tab.isAccepted = !reply.error;
  if (!reply.error) rememberInForm(profile, presented);
  changed();
  if (reply.error || !conn(profile)) return;
  // The form of a connection without a password opens only for a user who is still here.
  if (!conn(profile)!.needsPassword || state.active === tab.id) await connect(profile);
  else
    say(`The certificate is accepted. ${placeName(place)} needs its password.`, {
      about: `connect:${profile}`,
      stay: true,
      action: { label: "Enter it…", run: () => void connect(profile) },
    });
}

/** An open form would otherwise save the earlier certificate again. */
function rememberInForm(profileId: string, pinnedCert: string) {
  for (const tab of state.tabs)
    if (tab.kind === "connection" && tab.profile === profileId) tab.draft = { ...tab.draft, pinnedCert };
}

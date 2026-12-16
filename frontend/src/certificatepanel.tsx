// What the connection's tab shows while the server's certificate is not the
// remembered one: both certificates in full, and one action. See
// certificateActions.ts for what may be accepted.
import { conn, type ConnectionTab } from "./store";
import type { CertificateChange } from "./types";
import { vis } from "./text";
import { Banner, Btn, Chip, StateWord, T } from "./ui";
import { connectionWord } from "./words";
import { connectionsUnconfirmed } from "./heldViews";
import {
  acceptCertificate,
  certificateMovedOn,
  closeCertificatePanel,
  reviewCertificate,
} from "./certificateActions";

export function CertificatePanel(props: { tab: ConnectionTab; shown: CertificateChange }) {
  const { tab, shown } = props;
  const connection = tab.profile ? conn(tab.profile) : undefined;
  if (!connection) return null;
  const { profile } = connection;
  const movedOn = !tab.busy && certificateMovedOn(tab); // accepting it also settles the change
  return (
    <div class="certificate-panel">
      <div class="ohead">
        <span class="title">Changed certificate</span>
        <Chip profile={profile} />
        <span class="id">{vis(`${profile.host}:${profile.port}`)}</span>
        <StateWord word={connectionWord(connection, connectionsUnconfirmed())} />
      </div>
      <Banner error={tab.error} />
      <p>
        This server presents a different certificate from the one remembered. No login was sent. SQL Server
        makes a new certificate each time it starts unless it has been given one, so this is expected after a
        restart. If you did not restart it, something else may be answering at this address.
      </p>
      <dl class="fingerprints">
        <dt>Remembered (SHA-256)</dt>
        <dd id="cert-remembered">
          <T text={shown.remembered} cls="id" />
        </dd>
        <dt>Presented now (SHA-256)</dt>
        <dd id="cert-presented">
          <T text={shown.presented} cls="id" />
        </dd>
      </dl>
      {movedOn && (
        <MovedOnNotice
          connection={connection.certificateChange}
          onLook={() => reviewCertificate(profile.id)}
        />
      )}
      <div class="afoot">
        <Btn
          id="accept-certificate"
          cls="primary"
          about={profile.label}
          disabled={tab.busy || movedOn}
          onClick={() => void acceptCertificate(tab)}
        >
          Accept and connect
        </Btn>
        <Btn about={`certificate of ${profile.label}`} onClick={() => closeCertificatePanel(tab)}>
          Close
        </Btn>
        {tab.busy && (
          <span class="st t-info">
            <span class="g">◌</span>working
          </span>
        )}
      </div>
    </div>
  );
}

/** Says that what is on screen is no longer what the server presents. */
function MovedOnNotice(props: { connection: CertificateChange | null; onLook: () => void }) {
  return (
    <div class="banner t-warn certificate-moved" role="alert">
      <strong>⚠ CHANGED AGAIN</strong>
      {props.connection ? (
        <span class="reason">
          The server has presented another certificate since this one was shown. Look at the new one before
          accepting it.{" "}
          <Btn id="look-certificate" cls="small" onClick={props.onLook}>
            Show the new certificate
          </Btn>
        </span>
      ) : (
        <span class="reason">
          No certificate waits to be accepted any more. Close this and look at the connection's state.
        </span>
      )}
    </div>
  );
}

// The page for a server that presents another certificate than the remembered
// one: both in full, and one action. certificateActions.ts says what may be accepted.
import { acceptCertificate, certificateMovedOn, reviewCertificate } from "./certificateActions";
import { Band } from "./bands";
import { closeTab } from "./opentabs";
import { EmptyPage } from "./page";
import { type CertificateTab, conn } from "./store";
import { vis } from "./text";
import { Btn, T } from "./ui";
import { shownWait } from "./waits";
import { WaitView } from "./waitview";

export function CertificatePage(props: { tab: CertificateTab }) {
  const { tab } = props;
  const connection = conn(tab.profile);
  if (!connection) return null;
  const { label, host, port } = connection.profile;
  const wait = shownWait({ profile: tab.profile });
  if (tab.isAccepted)
    return (
      <EmptyPage title="Accepted">
        <p>
          Troth remembers the certificate that <T text={label} /> presents now.
        </p>
        {wait && <WaitView wait={wait} />}
      </EmptyPage>
    );
  const hasMovedOn = !tab.busy && certificateMovedOn(tab);
  return (
    <>
      {tab.error && (
        <Band tone="bad">
          <T text={tab.error} />
        </Band>
      )}
      {hasMovedOn && <MovedOn tab={tab} />}
      <div class="page certificate">
        <h2>Did you restart the server at {vis(`${host}:${port}`)}?</h2>
        <p>It presents another certificate than the one that Troth remembers. No login was sent.</p>
        <p>
          SQL Server makes a new certificate every time it starts, unless it was given one. After restarting a
          container this is expected: accept it. If you did not restart it, something else may be answering at
          this address. Check first.
        </p>
        <div class="actions">
          {wait ? (
            <WaitView wait={wait} />
          ) : (
            <>
              <Btn
                id="accept-certificate"
                about={label}
                disabled={tab.busy || hasMovedOn}
                onClick={() => void acceptCertificate(tab)}
              >
                Accept and connect
              </Btn>
              <Btn onClick={() => closeTab(tab)}>Not now</Btn>
            </>
          )}
        </div>
        <h3>SHA-256 of both certificates</h3>
        <dl class="fingerprints">
          <dt>Remembered</dt>
          <dd id="cert-remembered">
            <Fingerprint text={tab.shown.remembered} other={tab.shown.presented} />
          </dd>
          <dt>Presented now</dt>
          <dd id="cert-presented">
            <Fingerprint text={tab.shown.presented} other={tab.shown.remembered} />
          </dd>
        </dl>
        <p class="quiet">Either way Troth compares every database with the one seen before under its name.</p>
      </div>
    </>
  );
}

/** In groups of eight. Those that differ are marked, so that nobody has to compare 64 digits by eye. */
function Fingerprint(props: { text: string; other: string }) {
  const groups = props.text.match(/.{1,8}/gs) ?? [];
  return (
    <span class="code">
      {groups.map((group, i) => {
        const isSame = group === props.other.slice(i * 8, i * 8 + 8);
        return <T key={i} text={group} cls={"digits" + (isSame ? "" : " differs")} />;
      })}
    </span>
  );
}

/** Says that what is on screen is no longer what the server presents. */
function MovedOn(props: { tab: CertificateTab }) {
  const { profile } = props.tab;
  if (!conn(profile)?.certificateChange)
    return (
      <Band tone="warn" cls="certificate-moved">
        No certificate waits to be accepted any more.
      </Band>
    );
  return (
    <Band
      tone="warn"
      cls="certificate-moved"
      step={{ label: "Show the new certificate", run: () => reviewCertificate(profile) }}
    >
      <b>Changed again.</b> The server has presented another certificate since this one was shown. Look at the
      new one before accepting it.
    </Band>
  );
}

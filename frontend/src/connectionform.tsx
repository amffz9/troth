// The connection form (design §3.1), a tab rather than a dialog. The core
// validates; the form shows its refusals as given. When the server's
// certificate changed, the tab shows certificatepanel.tsx instead.
import { useLayoutEffect, useRef } from "preact/hooks";
import { changed, conn, type ConnectionTab, state } from "./store";
import type { ConnectionView, Profile, TLSPolicy } from "./types";
import { Banner, Btn, Chip, StateWord, T } from "./ui";
import { connectionWord } from "./words";
import { connectionsUnconfirmed } from "./heldViews";
import { CertificatePanel } from "./certificatepanel";
import { reviewCertificate } from "./certificateActions";
import { focusSoon } from "./focus";
import { colourNames, freeSwatch } from "./connectionSwatch";
import {
  connectFromTab,
  deleteConnection,
  disconnect,
  saveConnection,
  typedDatabaseNames,
} from "./connectionActions";

export function ConnectionPanel(props: { tab: ConnectionTab }) {
  return props.tab.certificate ? (
    <CertificatePanel tab={props.tab} shown={props.tab.certificate} />
  ) : (
    <ConnectionForm tab={props.tab} />
  );
}

function ConnectionForm(props: { tab: ConnectionTab }) {
  const tab = props.tab;
  const draftProfile = tab.draft;
  const savedConnection = tab.profile ? conn(tab.profile) : undefined;
  const pwRef = useRef<HTMLInputElement>(null);
  const labelRef = useRef<HTMLInputElement>(null);
  // As soon as the form is there: a later effect could come after the user has
  // moved on, and focusSoon would not know.
  useLayoutEffect(() => {
    const want = tab.focus;
    if (!want) return;
    tab.focus = undefined;
    // Two frames: after the focus moves already queued (palette closing, tab activation).
    focusSoon(() => (want === "password" ? pwRef : labelRef).current, 2);
  }, [tab.focus, tab.id]);
  const set = (k: keyof typeof draftProfile) => (e: Event) => {
    (draftProfile as unknown as Record<string, unknown>)[k] = (e.currentTarget as HTMLInputElement).value;
    changed();
  };
  const setLabel = (e: Event) => {
    draftProfile.label = (e.currentTarget as HTMLInputElement).value;
    if (!tab.swatchChosen) Object.assign(draftProfile, freeSwatch(draftProfile.label, state.conns));
    changed();
  };
  const setSwatch = (k: "colour" | "glyph") => (e: Event) => {
    tab.swatchChosen = true;
    set(k)(e);
  };
  const submit = (e: Event) => {
    e.preventDefault();
    void (tab.profile && !dirty(tab) ? connectFromTab(tab) : saveConnection(tab, true));
  };
  return (
    <form class="connform" onSubmit={submit} autocomplete="off">
      <div class="ohead">
        <span class="title">{tab.profile ? "Connection" : "New connection"}</span>
        {savedConnection && <Chip profile={savedConnection.profile} />}
        {savedConnection && <StateWord word={connectionWord(savedConnection, connectionsUnconfirmed())} />}
        {savedConnection?.message && <T text={savedConnection.message} />}
        {savedConnection?.certificateChange && (
          <Btn
            cls="small warn"
            about="changed certificate"
            onClick={() => reviewCertificate(savedConnection.profile.id)}
          >
            Review
          </Btn>
        )}
      </div>
      <Banner error={tab.error} />
      <div class="fields">
        <label>
          Label
          <input ref={labelRef} value={draftProfile.label} onInput={setLabel} required />
        </label>
        <label>
          Colour
          <select value={draftProfile.colour} onChange={setSwatch("colour")} aria-describedby="hint-swatch">
            {colourNames.map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </select>
        </label>
        <label>
          Glyph
          <input
            id="conn-glyph"
            value={draftProfile.glyph}
            onInput={setSwatch("glyph")}
            maxLength={2}
            class="short"
            required
            aria-describedby="hint-swatch"
          />
          <span class="field-hint" id="hint-swatch">
            One or two characters. Colour and glyph together mark this connection everywhere; no two
            connections share both.
          </span>
        </label>
        <label>
          Environment
          <select
            value={draftProfile.environment ?? ""}
            onChange={set("environment")}
            aria-describedby="hint-environment"
          >
            <option value="">not set</option>
            <option value="dev">dev</option>
            <option value="staging">staging</option>
            <option value="live">live</option>
          </select>
          <span class="field-hint" id="hint-environment">
            On dev and staging, what is open is read again when you come back to this window. On live, and
            while this is not set, nothing is read again unless you ask.
          </span>
        </label>
        <label>
          Address
          <input
            value={draftProfile.host}
            onInput={set("host")}
            spellcheck={false}
            aria-describedby="hint-host"
          />
          <span class="field-hint" id="hint-host">
            An IP address such as 127.0.0.1, or a name such as db.example.com.
          </span>
        </label>
        <label>
          Port
          <input value={String(draftProfile.port)} onInput={set("port")} inputMode="numeric" class="short" />
        </label>
        <label>
          TLS name
          <input
            value={draftProfile.tlsName ?? ""}
            onInput={set("tlsName")}
            spellcheck={false}
            aria-describedby="hint-tls-name"
          />
          <span class="field-hint" id="hint-tls-name">
            The name the certificate is checked against with “Encrypt and verify”. Empty means the address.
          </span>
        </label>
        <label>
          TLS
          <select value={draftProfile.tlsPolicy} onChange={set("tlsPolicy")} aria-describedby="hint-tls">
            {tlsOptions.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
              </option>
            ))}
          </select>
          <span class="field-hint" id="hint-tls">
            {tlsOptions.find((option) => option.value === draftProfile.tlsPolicy)?.explanation}
          </span>
        </label>
        <label>
          Login
          <input value={draftProfile.user} onInput={set("user")} spellcheck={false} />
        </label>
        <label>
          Password
          <input
            id="conn-password"
            ref={pwRef}
            type="password"
            value={tab.password}
            onInput={(e) => {
              tab.password = (e.currentTarget as HTMLInputElement).value;
              changed();
            }}
            aria-describedby="hint-password"
          />
          <span class="field-hint" id="hint-password">
            {passwordHint(savedConnection, draftProfile)}
          </span>
        </label>
        <label class="check">
          <input
            type="checkbox"
            checked={tab.savePassword}
            onChange={(e) => {
              tab.savePassword = (e.currentTarget as HTMLInputElement).checked;
              changed();
            }}
          />
          Save the password in the system's credential store
        </label>
        <NamedDatabases tab={tab} />
      </div>
      {draftProfile.tlsPolicy === "trust-unverified" && (
        <div class="banner t-warn">
          <strong>⚠</strong>
          <span class="reason">
            An unverified certificate is trusted by explicit choice. The connection carries a permanent badge.
          </span>
        </div>
      )}
      <div class="afoot">
        <button type="submit" class="btn primary" disabled={tab.busy}>
          {tab.profile ? (dirty(tab) ? "Save and connect" : "Connect") : "Save and connect"}
        </button>
        <Btn disabled={tab.busy} onClick={() => void saveConnection(tab, false)}>
          Save
        </Btn>
        {savedConnection && savedConnection.transport === "connected" && (
          <Btn onClick={() => void disconnect(savedConnection.profile.id)}>Disconnect</Btn>
        )}
        {tab.profile && (
          <Btn cls={tab.confirmDelete ? "danger" : ""} onClick={() => void deleteConnection(tab)}>
            {tab.confirmDelete ? "Confirm: delete this connection" : "Delete"}
          </Btn>
        )}
        {tab.confirmDelete && (
          <Btn
            onClick={() => {
              tab.confirmDelete = false;
              changed();
            }}
          >
            Keep it
          </Btn>
        )}
        {tab.busy && (
          <span class="st t-info">
            <span class="g">◌</span>working
          </span>
        )}
      </div>
    </form>
  );
}

/** One field for each name, because a name can contain any character that would separate them. */
function NamedDatabases(props: { tab: ConnectionTab }) {
  const names = props.tab.namedDatabases;
  const fieldset = useRef<HTMLFieldSetElement>(null);
  const add = () => {
    names.push("");
    changed();
    focusSoon(() => [...(fieldset.current?.querySelectorAll("input") ?? [])].at(-1) ?? null);
  };
  const remove = (index: number) => {
    names.splice(index, 1);
    changed();
    focusSoon(() => fieldset.current?.querySelector<HTMLElement>(".add") ?? null);
  };
  return (
    <fieldset ref={fieldset} class="named-databases" aria-describedby="hint-named">
      <legend>Databases named by hand</legend>
      {names.map((name, index) => (
        <div key={index} class="named-database">
          <input
            value={name}
            aria-label={`Database name ${index + 1}`}
            spellcheck={false}
            onInput={(e) => {
              names[index] = (e.currentTarget as HTMLInputElement).value;
              changed();
            }}
          />
          <Btn onClick={() => remove(index)} title={`Remove database name ${index + 1}`}>
            Remove
          </Btn>
        </div>
      ))}
      <Btn cls="add" onClick={add}>
        Add a database
      </Btn>
      <span class="field-hint" id="hint-named">
        Only needed when the login cannot list databases.
      </span>
    </fieldset>
  );
}

// Short labels fit the select at any width; the explanation of the chosen one
// is shown in full under it, so nothing is cut.
const tlsOptions: Array<{ value: TLSPolicy; label: string; explanation: string }> = [
  {
    value: "pin-first-use",
    label: "Remember on first use",
    explanation:
      "Accepts any certificate on the first connection, also a self-signed or expired one, and asks you if it ever changes.",
  },
  {
    value: "verify",
    label: "Encrypt and verify",
    explanation:
      "The certificate must be valid for the TLS name and come from an authority this computer trusts. A self-signed or expired one is refused.",
  },
  {
    value: "trust-unverified",
    label: "Trust unverified",
    explanation:
      "Accepts any certificate every time and does not notice a change. The connection carries a permanent badge.",
  },
];

function passwordHint(saved: ConnectionView | undefined, draft: Profile): string {
  if (!saved) return "Kept for this session only, unless you save it below.";
  if (saved.profile.host !== draft.host || saved.profile.user !== draft.user)
    return "The password used so far is not sent to another host or login. Type the one for these.";
  return saved.needsPassword ? "Needed for this session." : "Leave empty to keep the stored password.";
}

function dirty(tab: ConnectionTab): boolean {
  const connection = tab.profile ? conn(tab.profile) : undefined;
  if (!connection) return true;
  const saved = connection.profile,
    draftProfile = tab.draft;
  return (
    saved.label !== draftProfile.label ||
    saved.colour !== draftProfile.colour ||
    saved.glyph !== draftProfile.glyph ||
    (saved.environment ?? "") !== (draftProfile.environment ?? "") ||
    saved.host !== draftProfile.host ||
    String(saved.port) !== String(draftProfile.port) ||
    (saved.tlsName ?? "") !== (draftProfile.tlsName ?? "") ||
    saved.tlsPolicy !== draftProfile.tlsPolicy ||
    saved.user !== draftProfile.user ||
    JSON.stringify(saved.namedDatabases ?? []) !== JSON.stringify(typedDatabaseNames(tab)) ||
    tab.savePassword
  );
}

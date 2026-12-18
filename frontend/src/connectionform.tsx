// The connection form (design §3.1), a tab rather than a dialog. The core
// validates; the form shows its refusals as given, at the field if it can.
import { useEffect, useLayoutEffect } from "preact/hooks";
import { Band } from "./bands";
import { reviewCertificate } from "./certificateActions";
import {
  connectFromTab,
  deleteConnection,
  engineOf,
  keepConnection,
  loadEngines,
  saveConnection,
} from "./connectionActions";
import { EngineField, FileField, IdleGroup, QueryTextsGroup } from "./connectionextras";
import {
  changesRoute,
  type ConnectionDraft,
  type FormField,
  isEdited,
  refusedField,
} from "./connectionDraft";
import { freeSwatch, offeredColours } from "./connectionSwatch";
import { chooseAccess, setDatabaseTag } from "./access";
import { focusSoon } from "./focus";
import { Choice, Choices, Group, type Option, SelectField, TextField } from "./formfields";
import { NamedDatabases } from "./nameddatabases";
import { vis } from "./text";
import { connectionState, isTrouble } from "./states";
import { changed, conn, type ConnectionTab, state } from "./store";
import type { Access as AccessSetting, ConnectionView, TLSPolicy } from "./types";
import { Btn, Glyph, T } from "./ui";
import { shownWait } from "./waits";
import { WaitView } from "./waitview";

const fieldIds: Record<FormField, string> = {
  host: "conn-address",
  port: "conn-port",
  user: "conn-login",
  password: "conn-password",
  label: "conn-label",
  glyph: "conn-glyph",
  file: "conn-file",
  idle: "conn-idle",
};

export function ConnectionForm(props: { tab: ConnectionTab }) {
  const { tab } = props;
  const { draft } = tab;
  const saved = tab.profile ? conn(tab.profile) : undefined;
  useWantedFocus(tab);
  useEffect(() => void loadEngines(), []);
  // Until the program has listed the engines, the saved connection says what its own is like.
  const engine =
    engineOf(draft.engine) ?? (saved?.profile.engine === draft.engine ? saved.engine : undefined);
  const fileBased = !!engine?.fileBased;

  const set = (values: Partial<ConnectionDraft>) => {
    Object.assign(draft, values);
    if (!tab.swatchChosen) Object.assign(draft, freeSwatch(draft.label, state.conns));
    changed();
  };
  const refused = tab.error === undefined ? undefined : refusedField(tab.error);
  const field = (name: FormField) => ({
    id: fieldIds[name],
    refusal: refused === name ? tab.error : undefined,
  });

  return (
    <>
      {!refused && <Trouble tab={tab} saved={saved} />}
      <form
        class="page connform"
        autocomplete="off"
        noValidate
        onSubmit={(event) => {
          event.preventDefault();
          if (!tab.busy) submit(tab, saved);
        }}
      >
        {!state.conns.length && (
          <p class="welcome">
            Troth shows the structure of a database, and says when it is old, partial or not certain. It
            changes nothing on a server. Start with a connection.
          </p>
        )}
        <Group title={fileBased ? "Database file" : "Server"}>
          <EngineField tab={tab} />
          {fileBased ? (
            <FileField tab={tab} set={set} field={field} />
          ) : (
            <div class="field-row">
              <TextField
                {...field("host")}
                label="Address"
                value={draft.host}
                onInput={(host) => set({ host })}
                hint="An IP address, or a name such as db.example.com."
                remedy={
                  draft.host.trim().toLowerCase() === "localhost" && (
                    <>
                      <Btn onClick={() => set({ host: "127.0.0.1" })}>Use 127.0.0.1</Btn>
                      <Btn onClick={() => set({ host: "::1" })}>Use ::1</Btn>
                    </>
                  )
                }
              />
              <TextField
                {...field("port")}
                label="Port"
                value={draft.port}
                onInput={(port) => {
                  tab.portTyped = true;
                  set({ port });
                }}
                numeric
                short
              />
            </div>
          )}
        </Group>
        <Group title="Queries">
          <Choice
            type="checkbox"
            id="conn-read-only"
            label="Read-only"
            explanation="Troth sends only statements that read. Turn this off to allow changes. Some MySQL and MariaDB statements commit immediately."
            checked={!draft.allowChanges}
            onChange={(isReadOnly) => set({ allowChanges: !isReadOnly })}
          />
          <SingleDatabases saved={saved} />
        </Group>
        {!fileBased && (
          <Group title="Login">
            {draft.engine === "sqlserver" && (state.info?.platform.os === "windows" || draft.windowsAuth) && (
              <Choice
                type="checkbox"
                id="conn-windows-auth"
                label="Windows authentication"
                explanation="Use the current Windows account. Saving removes any stored SQL password for this connection."
                checked={!!draft.windowsAuth}
                onChange={(enabled) => {
                  tab.password = "";
                  tab.savePassword = false;
                  set({ windowsAuth: enabled || undefined, user: "" });
                }}
              />
            )}
            {!draft.windowsAuth && (
              <>
                <div class="field-row">
                  <TextField
                    {...field("user")}
                    label={`${engine?.name ?? "Server"} login`}
                    value={draft.user}
                    onInput={(user) => set({ user })}
                  />
                  <TextField
                    {...field("password")}
                    label="Password"
                    isSecret
                    value={tab.password}
                    onInput={(password) => {
                      tab.password = password;
                      changed();
                    }}
                    hint={passwordHint(saved, draft)}
                  />
                </div>
                <Choice
                  type="checkbox"
                  id="conn-save-password"
                  label={`Keep the password in ${credentialStore()}`}
                  explanation="Without this, a password typed here is forgotten when Troth closes, and one kept earlier is removed."
                  checked={tab.savePassword}
                  onChange={(isKept) => {
                    tab.savePassword = isKept;
                    changed();
                  }}
                />
              </>
            )}
          </Group>
        )}
        {!fileBased && (
          <Group title="Certificate">
            <CertificateCheck draft={draft} set={set} />
          </Group>
        )}
        <Group title="Looks">
          <Looks tab={tab} set={set} field={field} fileBased={fileBased} />
        </Group>
        <Group title="Databases">
          <SelectField<"manual" | "focus">
            id="conn-refresh"
            label="Refresh the catalog"
            value={draft.refreshMode}
            options={[
              { value: "focus", label: "When I come back to Troth" },
              { value: "manual", label: "Only when I ask" },
            ]}
            onChange={(refreshMode) => set({ refreshMode })}
          />
          <p class="field-hint">
            Coming back to Troth reads loaded catalogs again once they are five minutes old, and with them the
            details on screen. It reads structure only. Queries never run again by themselves.
          </p>
          {!fileBased && (
            <Choice
              type="checkbox"
              id="conn-only-named"
              label="Automatically load only the databases listed below"
              explanation="Other databases remain visible. An empty list skips all automatic catalog loads. This does not restrict SQL access or close existing sessions."
              checked={!!draft.onlyLoadNamed}
              onChange={(onlyLoadNamed) => set({ onlyLoadNamed })}
            />
          )}
          {!fileBased && draft.onlyLoadNamed && !!saved?.databases?.length && (
            <details>
              <summary>Choose from {saved.databases.length} known databases</summary>
              {saved.databases.map(({ id, name }) => (
                <Choice
                  key={id}
                  type="checkbox"
                  id={`load-${id}`}
                  label={vis(name)}
                  checked={draft.namedDatabases.includes(name)}
                  onChange={(include) =>
                    set({
                      namedDatabases: include
                        ? [...draft.namedDatabases, name]
                        : draft.namedDatabases.filter((item) => item !== name),
                    })
                  }
                />
              ))}
            </details>
          )}
          {!fileBased && (
            <details open={draft.onlyLoadNamed || draft.namedDatabases.length > 0}>
              <summary>
                {draft.onlyLoadNamed ? "Selected names" : "Add databases missing from discovery"}
              </summary>
              <NamedDatabases names={draft.namedDatabases} />
            </details>
          )}
        </Group>
        <IdleGroup tab={tab} set={set} field={field} fileBased={fileBased} />
        <QueryTextsGroup tab={tab} set={set} />
        <Dock tab={tab} saved={saved} />
      </form>
    </>
  );
}

/** Moves the focus to the field that somebody asked for when opening the form. */
function useWantedFocus(tab: ConnectionTab) {
  // As soon as the form is there: a later effect could come after the user has
  // moved on, and focusSoon would not know.
  useLayoutEffect(() => {
    const field = tab.focus;
    if (!field) return;
    tab.focus = undefined;
    // Two frames: after the focus moves already queued (palette closing, tab activation).
    focusSoon(() => {
      const input = document.getElementById(fieldIds[field]) as HTMLInputElement | null;
      input?.select(); // typing replaces the suggested address
      return input;
    }, 2);
  }, [tab.focus, tab.id]);
}

/** Above the form: what was refused, or what is wrong with the connection. Each is said once. */
function Trouble(props: { tab: ConnectionTab; saved: ConnectionView | undefined }) {
  const { tab, saved } = props;
  const now = saved && connectionState(saved);
  const trouble = isTrouble(now) ? now : undefined;
  return (
    <>
      {tab.error !== undefined && !trouble?.why.includes(tab.error) && (
        <Band tone="bad">
          <T text={tab.error} />
        </Band>
      )}
      {saved && trouble && (
        <Band
          tone={trouble.tone}
          about="the changed certificate"
          step={
            saved.certificateChange
              ? { label: "Review…", run: () => reviewCertificate(saved.profile.id) }
              : undefined
          }
        >
          <b>
            <T text={trouble.word} />
          </b>{" "}
          <T text={trouble.why} />
        </Band>
      )}
    </>
  );
}

const accessChoices: Array<Option<AccessSetting>> = [
  { value: "", label: "As the connection" },
  { value: "read-only", label: "Read-only" },
  { value: "writable", label: "Allow changes" },
];

/**
 * The exceptions single databases have. They belong to the databases and not
 * to the form, so each takes effect at once, as from the database's menu.
 */
function SingleDatabases(props: { saved: ConnectionView | undefined }) {
  const { saved } = props;
  const databases = saved?.databases ?? [];
  if (!saved || !databases.length)
    return <p class="field-hint">Once connected, a single database can have a setting of its own.</p>;
  const own = databases.filter((database) => database.ownAccess || database.ownTag);
  return (
    <details class="single-databases" open={own.length > 0}>
      <summary>
        {own.length ? `${own.length} of ${databases.length} databases have their own` : "Single databases"}
      </summary>
      <p class="field-hint">These take effect at once, without Save.</p>
      {databases.map((database) => {
        const place = { profile: saved.profile.id, db: database.id };
        return (
          <div class="field-row" key={database.id}>
            <SelectField
              id={`access-${database.id}`}
              label={vis(database.name)}
              value={database.ownAccess}
              options={accessChoices}
              onChange={(access) => chooseAccess(place, access)}
            />
            <TextField
              id={`tag-${database.id}`}
              label="Tag"
              value={database.ownTag}
              maxLength={24}
              onChange={(tag) => void setDatabaseTag(place, tag)}
            />
          </div>
        );
      })}
    </details>
  );
}

const certificateChecks: Array<Option<TLSPolicy>> = [
  {
    value: "pin-first-use",
    label: "Remember on first use",
    explanation:
      "Takes the certificate it meets first, also a self-signed or expired one, and asks you if it ever changes. The first connection itself is not checked.",
  },
  {
    value: "verify",
    label: "Verify",
    explanation:
      "The certificate must be valid for the address, or for the name you give, and come from an authority this computer trusts. A self-signed or expired one is refused.",
  },
  {
    value: "trust-unverified",
    label: "Trust without checking",
    explanation:
      "Takes any certificate every time and does not notice a change. The connection says “not verified” wherever it appears.",
  },
];

/** The usual choice needs no thought, so the others wait behind one line. */
function CertificateCheck(props: {
  draft: ConnectionDraft;
  set: (values: Partial<ConnectionDraft>) => void;
}) {
  const { draft, set } = props;
  const isUsual = draft.tlsPolicy === "pin-first-use";
  return (
    <details open={!isUsual}>
      <summary>
        {isUsual ? "Remembered on first use, and checked against that from then on" : "How it is checked"}
      </summary>
      <Choices
        name="certificate-check"
        label="How the certificate is checked"
        value={draft.tlsPolicy}
        options={certificateChecks}
        onChange={(tlsPolicy) => set({ tlsPolicy })}
      />
      {draft.tlsPolicy === "verify" && (
        <TextField
          id="conn-tls-name"
          label="Name on the certificate"
          value={draft.tlsName}
          onInput={(tlsName) => set({ tlsName })}
          hint="Leave empty to use the address."
        />
      )}
      {draft.tlsPolicy === "trust-unverified" && (
        <p class="refusal">Another server could answer in its place, and receive the password.</p>
      )}
    </details>
  );
}

function Looks(props: {
  tab: ConnectionTab;
  set: (values: Partial<ConnectionDraft>) => void;
  field: (name: FormField) => { id: string; refusal?: string };
  fileBased: boolean;
}) {
  const { tab, set, field, fileBased } = props;
  const { label, colour, glyph } = tab.draft;
  /** From now on colour and letters no longer follow the name. */
  const choose = (swatch: { colour: string } | { glyph: string }) => {
    tab.swatchChosen = true;
    set(swatch);
  };
  return (
    <div class="field-row looks">
      <TextField
        {...field("label")}
        label="Name"
        value={label}
        onInput={(typed) => set({ label: typed })}
        hint={fileBased ? "Empty uses the file's name." : "Empty uses the address."}
      />
      <SelectField
        id="conn-colour"
        label="Colour"
        value={colour}
        options={offeredColours(colour).map((name) => ({ value: name, label: name }))}
        onChange={(chosen) => choose({ colour: chosen })}
      />
      <TextField
        {...field("glyph")}
        label="Letters"
        value={glyph}
        maxLength={2}
        short
        onInput={(typed) => choose({ glyph: typed })}
      />
      <TextField
        id="conn-tag"
        label="Tag"
        value={tab.draft.tag}
        maxLength={24}
        onInput={(tag) => set({ tag })}
        hint="Optional: your own word, such as live. It decides nothing."
      />
      <div class="form-field">
        <span class="label">Its mark</span>
        <span class="mark-shown">
          <Glyph profile={{ colour, glyph: glyph || "?" }} />
        </span>
      </div>
    </div>
  );
}

/** Whether the main button has to connect after saving. A new name or setting ends no session. */
const mustConnect = (tab: ConnectionTab, saved: ConnectionView | undefined) =>
  saved?.transport !== "connected" || tab.password !== "" || changesRoute(tab.draft, saved.profile);

function submit(tab: ConnectionTab, saved: ConnectionView | undefined) {
  const isSaved = saved && !isEdited(tab.draft, saved.profile) && !tab.savePassword;
  const connects = mustConnect(tab, saved);
  if (isSaved && connects) void connectFromTab(tab);
  else saveConnection(tab, connects);
}

/** The buttons, always in sight below the fields. */
function Dock(props: { tab: ConnectionTab; saved: ConnectionView | undefined }) {
  const { tab, saved } = props;
  const connects = mustConnect(tab, saved);
  const wait = tab.profile ? shownWait({ profile: tab.profile }) : undefined;
  return (
    <div class="dock">
      <button type="submit" class="btn primary" disabled={tab.busy}>
        {!connects ? "Save" : saved?.transport === "connected" ? "Save and reconnect" : "Connect"}
      </button>
      {connects && (
        <Btn disabled={tab.busy} onClick={() => saveConnection(tab, false)}>
          Save only
        </Btn>
      )}
      {wait && <WaitView wait={wait} />}
      {saved && <RemoveButtons tab={tab} />}
    </div>
  );
}

function RemoveButtons(props: { tab: ConnectionTab }) {
  const { tab } = props;
  if (!tab.confirmDelete)
    return (
      <span class="dock-end">
        <Btn disabled={tab.busy} onClick={() => void deleteConnection(tab)}>
          Remove from Troth…
        </Btn>
      </span>
    );
  return (
    <span class="dock-end">
      <span class="quiet">Troth removes the connection and password. Query texts remain in history.</span>
      <Btn id="keep-connection" onClick={() => keepConnection(tab)}>
        Keep it
      </Btn>
      <Btn cls="danger" onClick={() => void deleteConnection(tab)}>
        Remove it
      </Btn>
    </span>
  );
}

function credentialStore(): string {
  switch (state.info?.platform.os) {
    case "windows":
      return "Windows Credential Manager";
    case "darwin":
      return "the macOS Keychain";
    default:
      return "the system's credential store";
  }
}

function passwordHint(saved: ConnectionView | undefined, draft: ConnectionDraft): string {
  if (!saved) return "";
  if (saved.profile.host !== draft.host || saved.profile.user !== draft.user)
    return "The password used so far is not sent to another host or login. Type the one for these.";
  return saved.needsPassword ? "Needed for this session." : "Leave empty to use the one Troth has.";
}

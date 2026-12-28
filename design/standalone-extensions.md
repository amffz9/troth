# Standalone SQL editing for VS Code and JetBrains

**Recommendation** — ship offline SQL editing first. Keep connections, credentials and approvals in Troth Desktop through milestone 4. Decide separately whether the extension should eventually connect on its own. Milestones 1–4 are built; see [where they stand](#where-milestones-14-stand) and [the decision](#decision-after-milestone-4-independent-connections).

| Milestone | What users gain | Requires Desktop |
|---|---|---|
| 1. Highlighting | Read SQL in files and PHP strings before choosing a database | No. Development build for testing. |
| 2. Bundled helper | Install one extension and get highlighting offline | No. First public offline release. |
| 3. Local completion | Complete keywords and built-in functions while disconnected | No |
| 4. Connected assistance | Assign multiple databases to a project, semantic colors and trustworthy diagnostics | Yes, for database names only |

The [VS Code extension](../editors/vscode/README.md) and [JetBrains plugin](../editors/jetbrains/README.md) already provide completion, hover, definitions, target explanation and preview handoff through the [desktop proxy](../internal/editor/README.md). Keep those working. A user who only wants highlighting should never see a missing Desktop error or a binding prompt.

## 1. Highlight SQL before setup

Start with a shared fixture containing a SQL file, an ordinary PHP query and a PHP message such as “Select an option”. Demonstrate the same token ranges in both editors with Desktop closed. Use a development build of the helper here. Packaging follows in milestone 2.

| Area | Starting points in this repository |
|---|---|
| VS Code | [Controller](../editors/vscode/src/controller.ts) for startup, providers and commands. [Manifest](../editors/vscode/package.json) for activation, views and settings. Check when the current file-only document selector activates. |
| JetBrains | [Project service](../editors/jetbrains/src/main/kotlin/troth/jetbrains/TrothProjectService.kt) for session lifecycle and document tracking. [Plugin registration](../editors/jetbrains/src/main/resources/META-INF/plugin.xml) for the tool window and actions. Keep PHP dependencies optional. |
| Shared Go code | [Language server](../internal/editor/lsp/server.go) for grants and sessions. [Completion](../internal/editor/lsp/completion.go) already checks binding and catalog generations before returning names. Reuse those checks for new metadata views. |

| ID | Implementation | Done when |
|---|---|---|
| A1 | Add a shared range-based token service using `sqltext.Dialect.Tokens`. Classify keywords, quoted identifiers, variables, numbers, strings, comments, operators and punctuation. Use the target engine when known, otherwise a user-selectable dialect with a generic default. | Changing dialect recolors without editing. Fixtures cover T-SQL brackets, PostgreSQL dollar quotes, MySQL backticks, SQLite and unfinished input. |
| A2 | Extend [hostsql](../internal/editor/hostsql) to enumerate recognized fragments once per document version. Map tokens back to PHP source ranges. Handle single/double quotes, heredoc, nowdoc, concatenation, explicit markers and configured builders. | SQL is colored across literal pieces. PHP delimiters, escapes, interpolation and dynamic holes retain PHP colors. Ordinary prose such as “Select an option” stays untouched. Test emoji and CRLF. |
| A3 | VS Code — prototype semantic tokens for SQL and embedded PHP. Verify coexistence with other language providers. Use a scoped decoration fallback for embedded ranges if a provider owns the document. | Light, dark and high-contrast themes work. Turning semantic coloring off or installing another SQL/PHP provider causes neither double coloring nor loss of PHP symbols. |
| A4 | JetBrains — prototype a background highlighter using theme text attributes, limited to mapped ranges. Respect native injected SQL. Cover plain SQL files without Database Tools, including files treated as plain text. | Test with bundled SQL support on and off and with PHP support absent. No global file associations or IDE settings change. |
| A5 | Add separate **SQL files** and **Embedded SQL** controls with Auto, Troth and Off. Cache by document version, dialect and builder configuration. Cancel superseded work and clear obsolete spans. | Switching target, removing a marker or typing quickly leaves no stale color. Highlighting works offline and never triggers binding prompts, catalog reads or network calls. |

## 2. Package a small offline helper

- [ ] Build a separate Go command around [sqltext](../internal/sqltext), [PHP extraction](../internal/editor/lsp/extract.go) and local completion. Keep database drivers, credentials, desktop UI and persistent grants out of this binary. Inspect the actual dependency graph and measure the resulting build.
- [ ] Serve local requests over standard input/output even when Desktop is absent. Reuse the existing [link](../internal/editor/link) for optional companion features. The current proxy only offers document sync when disconnected. Ensure offline capabilities survive Desktop startup, shutdown and version mismatch without duplicate providers.
- [ ] Start with Windows x64 packages for both IDEs. Record helper size, compressed package size, startup time and idle memory. The local v0.5.1 desktop executable is 36,553,216 bytes. That is a comparison point only. Measure the new helper before deciding how to distribute additional platforms.
- [ ] Load the helper only from a verified installation path in a trusted project. Preserve the existing companion path for other supported configurations, including VS Code WSL. Never let project settings choose an executable. Explain unsupported platforms without repeatedly asking users to install Desktop.
- [ ] Test both packaged extensions on clean profiles with no Go, Desktop, SQL add-on or network access. Then test a Desktop user upgrading. Verify document cleanup on close, no source logging and no database traffic.

**Release check** — run the [VS Code integration suite](../editors/vscode/test/integration/suite.ts) and [JetBrains real server tests](../editors/jetbrains/src/test/kotlin/troth/jetbrains/RealServerTest.kt) with offline cases added. Update both READMEs, package descriptions, [protocol notes](../internal/editor/README.md) and [release instructions](../RELEASING.md).

## 3. Complete SQL without a catalog

- [ ] Reuse the [dialect word lists](../internal/complete/words_dialects.go) and cursor context. Add a catalog-free suggestion path. Today [complete.At](../internal/complete/complete.go) gates filling suggestions on an active database and [editor completion](../internal/editor/lsp/completion.go) can request a binding when unbound. Offline typing must bypass both requirements.
- [ ] Suggest keywords and built-in functions appropriate to the clause and selected dialect. Suppress suggestions inside comments, SQL string values, dynamic PHP expressions and unrelated prose. Preserve casing and safe single-literal edits.
- [ ] Default automatic suggestions on where the IDE lacks equivalent support. Offer **Auto**, **Troth** and **Manual** separately for SQL files and embedded SQL. Retain **Complete Here** and existing user choices. Test provider detection in both hosts before relying on it.

**Acceptance test** — type `SEL` and `SELECT COU` in a file and a PHP query. Offer `SELECT` and `COUNT` without prompting for setup. Connecting adds approved names without duplicate keywords. Disconnecting removes names while local suggestions continue.

## 4. Make connected editing easier

### 4a. Assign a database scope to a project folder

1. Offer **Assign Database Scope…** on the project root in VS Code and JetBrains, and from **Troth · Offline SQL**. For a bound project, show **Change Database Scope…**. Explain once that database names require Desktop. Keep offline features active if the user cancels.
2. Reuse **Start Troth** if installed and closed. After the link is ready, submit the explicit folder request once. Open the matching Desktop review directly. If Desktop is missing, offer install guidance and a path picker.
3. In Desktop, show the exact root, recent connections, searchable databases and any shared rules together. Offer **New connection** inline and return to the pending request after creation. Only the Desktop user can approve. Do not send credentials or a list of unapproved profiles to the IDE.
4. Refresh automatically after approval. Show **Troth · Billing + 12** for a default and twelve additional databases. Show the full selection, connection, environment and freshness in the status menu. Offer **Reconnect in Troth**, **Review rules**, **Explain Active Scope** or **Clear Database Scope…** as appropriate. Explain that clearing the folder grant also removes its aliases and file overrides.

**Acceptance test** — with a saved connection and Desktop closed, one IDE action opens the correct review. Choose the database and approve there. Suggestions appear without restarting either app. Repeat with a new profile, cancellation, expired request, changed rules, multi-root folders and two WSL distributions. No implicit approval or fallback to another target.

### 4b. Select many databases on one connection

The [Desktop editor picker](../frontend/src/editorsettings.tsx) already stores a default database and individual additional choices in [EditorTarget](../internal/api/editor.go). Reuse the search and bulk actions from [Choose databases](../frontend/src/nameddatabases.tsx) for scope approval. Keep Explorer visibility and automatic loading independent of the databases approved for an editor.

**Example** — choose the development server, search for `billing_`, click **Select all 12 matches**, then search for `shared` and add two more. Mark `billing_main` as default, review **14 selected** and approve once. Save the selection as **Billing development** to reuse it on another project.

- [ ] **Search and bulk select first.** Show one searchable checkbox list, **Select all matches**, **Clear matches**, **Show selected only** and a persistent total. Keep selections when the filter changes. Support Shift-click ranges and keyboard selection. Bulk actions affect only visible matches. Show how many selected databases are hidden by the filter.
- [ ] **Choose one default.** Mark a checked database as default for unqualified names. Switching the default keeps the old one checked. If the default is removed, require a replacement before saving. Qualified references such as `Archive.dbo.Orders` use only the named, approved database. Respect engine capabilities and keep single-database selection where cross-database references are unsupported.
- [ ] **Edit an existing scope in place.** Precheck its current members and show additions, removals and default changes before Desktop approval. Preserve file overrides and alias mappings. Extend the [current grant behavior](decisions.md#editors) to replace the folder target atomically, invalidate old suggestions and notify both IDEs. Cancel leaves the original scope intact.
- [ ] **Reuse frequent selections.** Save named groups locally per connection, with an optional default. Support **Add group** and **Replace selection** with a preview. Store explicit database identities. Changing a group or discovering a database matching a past search never expands an approved scope automatically. Flag missing or recreated members for review.
- [ ] **Paste a list.** Accept newline-separated database names, deduplicate matches and show unresolved or ambiguous names before applying. Changing connections resets the draft selection and never transfers approvals by name.

**Acceptance test** — use a connection with 500 databases. Select across two searches, clear one subset, change the default and reopen the saved scope. Verify the exact membership and default, including after a new matching database appears. Check that a second project can reuse the group with its own approval. Confirm Explorer settings stay unchanged and typing never loads all 500 catalogs.

### 4c. Add catalog-aware colors and diagnostics

- [ ] **Smarter colors.** Distinguish resolved tables, aliases, columns, parameters and functions using approved catalog data. Keep lexical colors when disconnected. Never imply an unknown name is wrong on partial data.
- [ ] **Diagnostics and quick fixes.** Start with ambiguous columns, invalid aliases and proven missing columns. Offer qualification, spelling fixes and source navigation. Suppress uncertain diagnostics in dynamic PHP. Re-extract after edits to verify the intended literal alone changed.

Only report unknown names on current, complete coverage for the relevant scope. Suppress uncertain results for unresolved aliases and dynamic SQL. Recheck document version, binding revision and catalog generations before publishing. Run the [two-database Orders example](editor-plugins.md#the-experience) and [editor scenarios](editor-plugins.md#experiment-and-release-gates). Revoke a grant mid-request and verify only lexical colors remain.

## Where milestones 1–4 stand

Built and tested, not yet released (the released version is 0.5.1; plugin builds are 0.2.0):

| Milestone | State | What was left out |
|---|---|---|
| 1. Highlighting | Done in both editors, from text alone. | |
| 2. Bundled helper | Done. `troth-editor` is 4.1–4.8 MB per platform, six platforms in each plugin; the VS Code package is 11 MB. | Signing of the helper on macOS and Windows. |
| 3. Local completion | Done: keywords, types and each engine's built-in functions with no database. | |
| 4a. Connect a folder | Done: **Connect Folder…** starts Troth, files the request, and Troth comes forward at the approval, where a closed connection can be opened and a new one added. | Install guidance when Troth is not installed at all; a status text that counts further databases. |
| 4b. Many databases | Search, **Tick all shown** and **Clear all shown** in the approval. | Changing an approved folder's databases in place (today: remove the folder and connect again, see [decisions](decisions.md#editors)); saved groups; pasting a list. |
| 4c. Colours and warnings | Tables and columns the database has are coloured; names it lacks are warned of, only where the names are fully known. | Quick fixes; colours for aliases, parameters and functions. |

The link reconnects by itself: the helper looks for Troth every second and offers everything from the start, so neither editor is restarted when Troth comes or goes.

## Decision after milestone 4: independent connections

**Recommendation: do not build them now. Keep Troth Desktop as the only owner of connections, passwords and approvals.** This is a recommendation from building milestones 1–4 and from tests on one Windows machine. It has not been tried with new users, which the question below still needs.

What the work showed:

- **The reason for asking has mostly gone.** The complaint was that the plugins did nothing until Desktop ran and a folder was approved. Now colour, keywords and functions work on install with nothing else present, and a database's names take one action in the editor and one approval in Troth, with Troth started and brought forward for the user. Run once with the real programs on Windows: the helper started Troth from the place Troth had recorded, the link came up, and the request arrived as waiting.
- **The cost is large and lands in the worst places.** The helper is 4 MB because it has no drivers, no passwords and no window. Independent connections need the four drivers and the core in it (the desktop program is 36 MB), times six platforms in each plugin, and connection forms, a password store and an approval screen written twice more, in VS Code's and JetBrains' own UI, each with its own tests. That is items B1–B5 and C1–C6 below: a second and third product surface.
- **It weakens the one rule that makes the plugins safe to install.** Today a plugin holds no password, opens no database, and a repository cannot make it do either; only the desktop window approves. Independent mode moves approval into the editor, next to project files and other extensions. The boundary can be drawn again there, but it has to be designed, reviewed and kept for every later feature.
- **Two owners of the same state.** Profiles, passwords and grants would live in Desktop and in the editor, with importing, switching and "which one answered" to explain. Every such question is one users do not have today.

What would change the recommendation:

1. People who want names but will not install Desktop at all, for example on a machine where they may install editor extensions but not programs. Ask for this in the plugin listings and count the answers.
2. Remote development (SSH, containers, native WSL) where the editor's side cannot reach a Desktop on the user's machine. Solve that first as a question of where the helper runs; it may need a forwarded link rather than its own connections.
3. Setup still stalling after 4a. Watch a few new users connect a folder: count app switches and where they stop.

If one of these holds, start with the smallest proof in the optional project below (one SQLite file, one server login, no saved password) before anything else.

**Better uses of the same effort, in this order:** change an approved folder's databases in place and save groups of databases (the rest of 4b); install guidance and a download link when Troth is missing; quick fixes for the warnings; a metadata tree in the editor fed by approved names only (item D2, which needs no independent connection).

## Later editor improvements

These can ship with Desktop still owning database access. Tree-based actions depend on adding a metadata view for approved targets.

- [ ] **Write SQL from the tree.** Generate a dialect-correct column list, bounded SELECT or JOIN from a foreign key. Preview changes before inserting into PHP. Never run generated SQL automatically.
- [ ] **Format SQL in place.** Support the IDE's format-selection action and a preview for embedded SQL. Preserve placeholders, comments, PHP escapes and interpolation. Decline edits that cross literal boundaries.
- [ ] **Find objects anywhere.** Search approved metadata from the command palette or Find Action, peek definitions, navigate foreign keys, pin favorites and reopen recent objects.
- [ ] **Explain embedded SQL.** Show why a string was detected or skipped. Add a marker or configure a builder argument from the caret. Preview the effect on a real example before saving the setting.
- [ ] **Team onboarding.** Offer a visual rule editor with a path simulator and reviewable diff. Write portable aliases only on explicit save. Let teammates map those aliases to their own profiles in one pass.
- [ ] **Troubleshooting.** Add a redacted health report with helper version, mode, dialect, rule status and catalog progress. Offer restart, retry, refresh and credential repair without restarting the IDE.

## Optional project · Independent database access

The following is a design option, outside milestones 1–4. If chosen, prototype one end-to-end connection with an existing SQLite file and one server login before building a full explorer. Reuse the shared Go core for connection behavior. Keep the two IDE forms thin and budget separately for each host's UI and tests.

### Proposed independent setup

1. Open a trusted project. SQL in a file or a recognized PHP string gets color immediately, even with no connection. Hover over the status item to see the dialect and how Troth picked it.
2. Click **Troth · Connect**. Offer **Recent**, **New connection**, **Paste connection URL**, **Open SQLite file** and **Try sample database**. Make the same actions available with no SQL file open.
3. For a new server, choose the engine, enter the host and select authentication. Show the default port inline. Keep certificate verification visible and put uncommon options under **Advanced**. **Test & choose database** checks the connection and opens a searchable picker. Preselect a database supplied in the URL.
4. Show one review screen with the server, account, database, environment, access, exact folder and any shared rules. **Use for this folder** saves the choice locally and starts loading names. A user who only wants to try it can choose a temporary scratch session instead. Saving a password is separate and opt-in.
5. The status changes to **Troth · Billing · Dev · Read-only** with progress until names are ready. Type `o.` in `SELECT o. FROM dbo.Orders o`, see columns, jump to the definition and reveal the table in the database tree. No reload or trip to settings.

On return, show the remembered target and one **Reconnect** action. A saved profile should never require retyping the host or rebuilding a binding. Opening a checkout alone should never initiate a database connection.

### B. Add a database runtime for independent mode

| ID | Implementation | Done when |
|---|---|---|
| B1 | Extract reusable initialization from [core.go](../cmd/troth/core.go) and [editor.go](../cmd/troth/editor.go). Build a UI-free helper with the real adapters, core, [language server](../internal/editor/lsp) and isolated demo data. | A packaged build on a clean machine can highlight, load a sample schema and complete a name with Desktop absent from PATH. No webview or background desktop window opens. |
| B2 | Package matching binaries by OS and architecture in the VSIX and plugin distribution. Validate the bundled path and negotiate protocol version, engines and capabilities at startup. | Offline installation works on each advertised platform. A missing or incompatible helper offers repair guidance. Never run a binary selected by a checkout. |
| B3 | Give standalone its own private settings directory, credential namespace and grants. Use a single owner for persistent state across windows, with isolated document sessions. Reuse user-restricted local IPC where needed. | Two IDEs can open different roots concurrently without corrupting profiles or leaking names. Closing the last client releases connections and exits the helper. A crash recovers without replaying actions. |
| B4 | Add **Standalone** and **Use Troth Desktop** in user settings. Default new installs to standalone. Preserve configured companion installs and prompt on upgrade when intent is unclear. | Switching explicitly clears old results and reconnects to the selected owner. Desktop closing never silently changes target, imports credentials or starts a second connection. |
| B5 | Keep executable launch, document sync and connection commands behind IDE trust checks. Validate local roots and WSL identity. Explain unsupported hosts in the status menu. | An untrusted project starts nothing. Multi-root folders and two WSL distributions with identical paths remain separate. Preserve the existing VS Code WSL companion route. |

### C. Connect without leaving the IDE

| ID | Implementation | Done when |
|---|---|---|
| C1 | Add a standalone-only management interface for user actions. Wrap [Core](../internal/api/api.go) and [Editors](../internal/api/editor.go) with narrowly scoped requests for profiles, test, connect, database selection, approval, refresh and disconnect. | The existing desktop editor link cannot invoke these operations. Language requests and project files cannot save profiles, grant access or trigger a test. |
| C2 | Build the connection picker and engine-driven form. Cover SQL Server including Windows authentication where supported, PostgreSQL, MySQL/MariaDB and existing SQLite files. Use core defaults for ports, authentication, certificate policy and read-only mode. | The form asks only for applicable fields. A SQLite picker never creates a missing file. A manually changed port survives edits. Keyboard-only setup works. |
| C3 | Add a masked paste field for supported connection URLs. Parse locally, display editable non-secret fields and reject unsupported options with explanations. Use the existing platform credential store, with session-only fallback. | No URL or password appears in logs, protocol traces, recent lists, project files or settings sync. Cancel discards staged secrets. Editing, replacing and forgetting a saved password behave like Desktop. |
| C4 | Implement a cancellable, temporary connection test and database picker. Separate testing from saving. Limit initial discovery to what the picker needs and load object names for selected databases only. | Failed tests and cancellation leave no profile, stored password, grant or open test connection. Bad login, unreachable host, certificate change and inaccessible database each show a specific recovery action. |
| C5 | Review and save the folder default in one action. Show shared rule matches and allow mapping aliases inline. Add **Switch database**, **Override this file**, **Clear override** and **Review changed rules**. | Changing the default preserves valid overrides and aliases. Reject a stale rule fingerprint. An unresolved alias never falls back. A file in an unbound folder never silently grants the whole folder. |
| C6 | Provide recent profiles, edit, duplicate without secrets, reconnect, disconnect, forget binding and delete. Distinguish closing a connection from revoking a folder. Warn about affected bindings before deletion. | Reopening a saved project takes one action plus any needed authentication. A revoked folder loses names immediately. A recreated database requires identity review. |

### D. Optional database workspace features

| ID | Implementation | Done when |
|---|---|---|
| D1 | Turn the status item into a target switcher. Show connection, database, environment, access and freshness in text. Put the most useful action first for each state. Include **Why this database?** with clickable rule lines. | Users can fix disconnected, failed, partial, stale and changed-rule states from the current editor. Production is distinguishable without color. |
| D2 | Add a VS Code sidebar and JetBrains tool window for approved databases, schemas, tables, views, columns and keys. Support filtering, refresh, copy qualified name, insert at caret and reveal from editor. | The tree and completion agree on target and freshness. Expand lazily, show partial results and cancel pending loads on disconnect. |
| D3 | Keep completion, hover and definition available in both modes. Offer an explicit choice of automatic suggestions or manual **Complete Here** during setup. Add **Open definition beside editor** and a return link to the tree. | With two databases containing different `Orders` columns, switching aliases changes completion and navigation together. Late responses from the old target disappear. |
| D4 | Add an IDE-native read-only **Preview SQL** for the selection or one statement at the caret. Show extracted SQL, source location, effective target, winning rule and unresolved PHP expressions. | No accidental whole-file preview, PHP evaluation, query execution or persisted SQL history. Target or document changes invalidate the preview. Desktop handoff remains optional. |
| D5 | Add **New SQL scratch** from the picker or tree. Give the buffer an explicit session-only target and dialect. | A user can try a sample or real connection without saving a file. Saving into a project asks how to resolve a different folder binding. Closing discards the temporary grant. |

### Separate decisions for execution, languages and remote hosts

1. **Query console and results.** Start with explicitly authorized reads, parameters, exact statement preview, row/time limits, paged results, cancellation and opt-in export. Require an independent execution grant, recheck target and text at run time, enforce engine restrictions and exclude powerful-login overrides. Never retry uncertain outcomes. Keep writes and transaction controls out of this milestone.
2. **More embedded languages.** Prioritize actual user examples. Each extractor must preserve host highlighting, map offsets reversibly and pass dynamic-expression and edit tests before enabling by default.
3. **Remote development.** Prove where the helper, credentials and network connection live for native WSL, SSH and containers separately. Show that location before connecting. Never forward local secrets automatically.

The key design decision is who may approve access. Today only the desktop window may approve it. The proposal gives that responsibility to trusted standalone IDE UI for its own state only. Keep management separate from ordinary language requests and the desktop proxy. Review that boundary before enabling real connections. The current [folder grant model](decisions.md#editors) also needs an explicit change for switching defaults and temporary scratch access.

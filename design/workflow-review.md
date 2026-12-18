# Where personal workflow became product behavior

Review of local main before 0.2, the December 16–17 Claude conversation and the v2.3 design. These are proposals. The original design already specified dev, staging and live in commit 5c43ea7. The conversation explains the use cases, but it doesn't establish who introduced each rule.

## What I'd change before building the plugins

Profiles now support selective loading and a separate refresh preference. Idle catalog connections expire and query tabs retain their sessions. The working tree also includes the query history fixes described below. The label and access redesign remains a proposal.

### 1. Make the effective permissions obvious

There is a fourth consequence missing from the proposed checkbox split. In [open.go](../internal/core/open.go), one known database without automatic refresh reduces concurrent catalog loads for the entire profile from three to one. Reusing that predicate would make turning off refresh for one large archive slow down unrelated databases.

Keep the existing **Name, Colour and Letters** in [the connection form](../frontend/src/connectionform.tsx). Add an optional free-text tag only if users need grouping across connections. Show the effective access mode in text on each tab. A tag called “live” can never answer whether a query can write.

| Decision | Recommended behavior |
|---|---|
| Allow changes | Read-only on by default. Database overrides inherit, require read-only, or allow changes after confirmation. Keep the existing rights checks and transaction protections. |
| Refresh on focus | Separate preference. Seed it once from the previous behavior. Never change it silently when access changes. |
| Catalog concurrency | Preserve existing limits on migration as a separate profile setting under Advanced. Default to one for new profiles until measured. |
| Editor access | Approve specific project and database pairs. A writable database grants no automatic access to an editor. |
| MCP | Keep the requested global stop when sensitive sources are connected (§10.5). Give it an explicit “Block MCP while connected” setting, initially on for live and unset. Preserve dev-only eligibility on migration and require separate approval. |

Migrate per-database exceptions before computing effective values. Preserve dev and staging as writable, live and unset as read-only, and existing words as optional tags. Preserve unset inheritance separately from explicit live. An older app must refuse an incompatible settings version. Test that renaming a tag changes neither permissions nor refresh, and that tightening access invalidates pending runs without hiding an open transaction.

### 2. Separate discovery from what stays open

The goal is fast browsing and completion without a login per query. Keeping a session open indefinitely for every database was an overly literal reading of “persistent”.

[The manual list](../frontend/src/nameddatabases.tsx) supplements discovery by default. With selection enabled, [the core](../internal/core/open.go) limits automatic catalog loading to exact names. A user with access to 200 databases can choose two, or start with discovery alone.

The SQL Server adapter reuses catalog sessions until they have been idle for ten minutes. Query tabs keep separate sessions. Permission checks are cached for a tab's current target and login. A query can change transaction state or switch databases, so checking the result of a run remains useful. No permission lookup is needed for each row, completion or keystroke.

Test with three accessible databases, two selected, and a fourth added later. Only the selected pair should acquire persistent catalog sessions. A qualified reference to the third should offer a deliberate load action. Discovery, catalog loading and SQL authorization remain distinct.

### 3. Keep cross-database reading separate from changing data

[The query design](../db-tool-design-v2.3.md) §10.2 blocks visible references from writable tabs to protected databases. That can surprise someone joining two catalogs for a report. A read-only checkbox alone won't explain the refusal.

Keep the guard. Explain the blocked target and offer to open the text in a separate reporting connection if configured. Do not silently reroute or run it. Broader support needs a reviewed login for every target and tests for hidden references. A statement starting with SELECT alone is insufficient evidence.

## Other places to loosen assumptions

| Evidence | Recommendation |
|---|---|
| [Profile validation](../internal/core/profiles.go) and the SQL Server adapter reject localhost. The form already suggests IPv4. | Offer explicit IPv4 and IPv6 loopback choices and save the literal selected. Keep destination and certificate checks. A Docker port mapping is one example. |
| [Core code](../internal/core/remember.go) identifies SQL Server system databases by four English names. | Ask the adapter to classify system databases before adding another engine. Keep the explicit opt-in. Test an ordinary database called model on a different engine. |
| §10.4 centers PhpStorm, unmarked PHP strings, a particular builder and WSL. | Keep those as demanding acceptance cases. Give plain SQL, other host languages and local workspaces independent paths. See the [plugin proposal](editor-plugins.md). |
| §3 and §10.5 combine opening every database with stopping MCP on any protected one. | Define “connected” explicitly before implementing MCP. A collapsed tree is no boundary. Show which connection stopped MCP and require deliberate re-enabling. |

## What I would keep

The original problem was misplaced and duplicate objects. Preserve database identity, replacement checks and whole-list replacement. Keep qualified names optional as they already are in [CompletionWanted](../internal/api/query.go). Preserve the explicit certificate choice and distinguish remembering the first certificate from trusting every subsequent one. Keep SQL Server first. The machine list is a test matrix, and the exact Mac database product remains unconfirmed in v2.3.

## What the older Claude records add

The old project folder contains one main transcript, eight nested agent transcripts and saved memories. The machine memory explicitly describes test priorities. The earlier v2.2 excerpts embedded in the main transcript (records 138–139, counting from one) give much more detail than §10.4. These were design ideas, not proof of user approval or working editor behavior.

* **Replacing the bundled database tool became a goal of its own.** The grading prompt assumes a PhpStorm user and the old plan explores disabling database support. The reported problem was wrong and duplicate tables. Start by letting users choose who supplies SQL suggestions. Preserve unrelated IDE features.
* **Two configuration files for a single database.** The older plan assumes shared project rules plus local bindings. Let a solo user bind a folder from the editor without writing to the repo. Shared rules become worthwhile once a team or multiple targets need them.
* **A portable alias still hardcodes a database name.** That breaks when two developers restore the same schema under different names. Bind the logical role locally to an exact database identity. Offer a required physical name only as an optional constraint.
* **A future third editor dictates the first two interfaces.** The old plan limits status reporting to what Zed could display. Share the meaning of states and let each IDE present them natively. A diagnostic on a PHP string is a poor place to report an offline desktop app.
* **Completing a file and running it share one decision.** A schema may be useful for hints in a migration or fixture that should never run against that connection. Share target resolution, authorize execution separately.

## Wider use and shared projects

The [OS login](../internal/platform/doc.go) is the user boundary. Shared OS accounts and separate Troth logins are out of scope. A future optional idle disconnect should default to off, explain what happens to saved credentials and avoid silently ending active work or pending transactions. Releasing idle catalog sessions does not sign anyone out.

| Priority | Where a personal assumption breaks | Decision or proposed acceptance test |
|---|---|---|
| Before wider rollout | A teammate removes a client connection and expects the SQL to disappear. The editor keeps up to 50 closed queries. | The removal prompt now explains retention. Add per-profile history controls and a reviewed “Forget saved queries for this connection” action covering open and closed tabs. Verify unrelated work survives. Never silently delete drafts. |
| Before wider rollout | Someone has disabled history. A damaged preferences file used to restore the default of saving SQL. | Recovery now pauses writes, preserves unreadable files and keeps saving off when only a recovery copy exists. A browser regression test also checks open transactions. Consider separating the history preference from the data file. |
| Before rolling out to teams | One user's local certificate policy becomes the default for every new remote server. | Preserve current saved settings. Make the first connection explain which identity checks apply. Test verified remote connections as well as containers. Treat a team's certificate requirements as explicit configuration. |
| Before plugin release | Two people check out the same repository. Their database names and permissions differ. | Share relative paths and logical aliases only. Store approvals, exact identities, passwords and recent SQL outside the checkout. Test two accounts using the same alias against different databases, including after re-cloning. |
| Before plugin release | A developer has access to client A and client B. An editor offers every database discovered by their login. | Require an approved catalog set per project. Even unloaded names and completion details can disclose information. Prove that project A cannot see client B through suggestions, search, hover, navigation or errors. |
| Before managed changes | A second user or deployment process needs to change a database while someone has an idle explorer open. | Test two independent clients. Verify catalog expiry and show which query tabs still hold sessions. |
| Usability | The user wants every reporting connection to share the same mark. The current [profile validator](../internal/core/profiles.go) requires a unique colour and glyph pair. | Allow shared grouping tags. Keep an unambiguous target in plain text, including the login when profiles otherwise look alike. Test with two accounts on the same server and with colour unavailable. |

Selection controls loading cost only. Deselecting a database does not clear cached names, revoke SQL access or close an existing connection. That distinction matters for shared projects.

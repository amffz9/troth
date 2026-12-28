# Troth for JetBrains and VS Code

See the [extension roadmap](standalone-extensions.md) for offline highlighting, bundled language support and a shorter Desktop approval flow. Independent database access remains an open decision.

Proposed companion plugins. This restores the editor workflows from v2.2 §§1.2 and 7, subject to v2.3 §10.4. The first deliverable is an editor experiment. All host integration choices below need verification in real installations.

## The experience

Open a repository, choose **Troth › Bind folder**, then approve a connection and database in Troth. Start typing in a SQL file or an ordinary PHP string. No repository file, annotations or database credentials are required in the IDE.

~~~php
$sql = 'SELECT o. FROM Billing.dbo.Orders AS o '
     . 'JOIN Archive.dbo.Orders a ON a.Id = o.Id';
~~~

At the first dot after o, offer only Billing's columns. After a, use Archive only if that target is approved and available. Changing either alias should immediately change the suggestions. Both databases contain Orders by design. This is the regression case to demonstrate before adding features.

### JetBrains

Start with PhpStorm. Package a Kotlin plugin with a base SQL integration and optional PHP integration. Test other JetBrains products independently. Do not require SQLScope or a bundled database license for the base path. Prove feasibility before promising that combination.

~~~
OrderRepository.php                              Troth · Billing ▾
  $sql = 'SELECT o.| FROM Billing.dbo.Orders o';
                  ┌──────────────────────────────────────┐
                  │ Id           int      Billing.Orders │
                  │ PlacedAt     datetime Billing.Orders │
                  └──────────────────────────────────────┘
Troth  ›  Explain target
  src/Repository/**    →  billing  →  Local SQL / Billing
  Folder default       →  reporting   (overridden)
  Catalog current         Read-only       [Open in Troth]
~~~

Use a status widget to open the inspector, editor actions for navigation and preview, and a small tool window for pinned object details. Navigate to a read-only definition showing the full path, columns and keys. Offer **Open in Troth** there. Avoid duplicating the whole explorer.

Test native completion contributors against a minimal LSP client. Prefer the simpler path that passes the popup and edit tests. When another provider owns SQL, offer explicit **Troth Complete** and keep automatic suggestions opt-in for that file type. Never edit IDE-wide settings. A user can choose Troth for PHP and leave SQL files alone.

### VS Code

Use a TypeScript extension and a local language client. Scope registrations to approved workspace folders and supported document schemes. Put the current target in the status bar. Clicking it opens a Quick Pick.

~~~
Troth · Local SQL / Billing · Read-only
  Explain target for OrderRepository.php
  Bind this file…                  Overrides folder scope
  Open Orders in Troth             Billing.dbo.Orders
  Preview statement in Troth       No execution
  Disconnect this folder
~~~

Expose the same actions in the Command Palette. Show object details in a read-only virtual document. Keep completion details short and put provenance in hover. When multiple providers are active, offer an explicit picker containing Troth items only. Restricted workspaces get no bridge, catalog or file transfer. Resolve each root separately. Untitled documents need an explicit temporary target.

## One shared implementation

1. The IDE starts a packaged proxy over standard input/output. Never use an executable path supplied by the repository. The proxy talks to the local desktop owner over a user-restricted named pipe or Unix socket. Negotiate protocol version and capabilities. No TCP listener, credentials or second catalog in either IDE.
2. Bind an approved workspace identity, editor session and root to a revocable grant in Troth. A WSL root includes its distribution and canonical path. Test the Windows proxy from WSL. If the route or mapping fails, show **Connect workspace** and return no names. Defer arbitrary remote hosts.
3. Use LSP for document changes, completion, hover and definition. Custom requests explain scope and open previews. Keep open document text in memory only. Never log source or add previews to saved query history by default. Disconnect clears document state and pending requests.
4. The shared Go layer resolves the target, extracts SQL, then calls [complete.At](../internal/complete/complete.go) with a catalog limited to approved targets. Reuse [UTF-16 offsets](../internal/api/query.go). Capture document version, binding revision and catalog generations for all referenced databases. Discard late results after any change. No SQL Server call per keystroke.
5. Return the replacement range, escaped insertion, qualified origin and freshness. If stale or partial state can't be seen in the popup, withhold uncertain items. Never diagnose a missing object from incomplete coverage. Offline, unbound or changed identity clears prior suggestions immediately.

### Binding and explanation

Start with a local folder default and optional file overrides. For sharing, accept a portable rule file such as the following proposed .troth/scope.toml.

~~~toml
[[rule]]
path = "src/**/*.php"
target = "billing"

[[rule]]
path = "src/Reports/**"
target = "reporting"
~~~

Keep approved bindings outside the checkout. Aliases resolve to profile ID, database identity and optional additional databases for qualified references. Names and colors are display only. Match normalized root-relative paths. Reject root escapes and duplicate exact rules. Local file override wins, then exact shared file, then last matching glob, then local folder default. An unbound winning alias blocks fallback. Show every match, source line and reason. Changed rules suspend affected grants until reviewed. External paths and ambiguous roots get no inherited binding.

### PHP extraction

Use a shared lexer and reversible source map. Start with single and double quotes, heredoc and nowdoc. Join adjacent constant pieces and straight-line appends to one known variable. Stop at uncertain control flow. Never evaluate PHP.

| Input | Behavior |
|---|---|
| SQL file, explicit marker or configured SQL argument | Full suggestions and supported diagnostics |
| Unmarked SELECT … FROM or UPDATE … SET | Suggest proven names. Suppress speculative errors. |
| “Select an option” or isolated WHERE fragment | Stay silent |
| Configured builder fragment | Use only tables established by that chain. Never assume a method named query takes SQL. |
| Dynamic value | Keep known table context. Never substitute a runtime value. |
| Dynamic identifier or clause | Withhold affected columns. Explain unresolved references on request. |

Only offer edits confined to one literal. Escape for its PHP quoting form, re-extract and verify that only the intended SQL span changed. Cancel on intervening edits. Include CRLF, emoji, escaped quotes, dollar signs and edits at concatenation boundaries in fixtures.

### Execution comes later

First ship **Preview statement in Troth**. Display the exact selection or a single unambiguous statement, origin, winning rule and effective database. Never silently expand to a file. Disable execution for incomplete extraction or unresolved parameters. A changed target requires a new preview.

For a later **Run in Troth** action, require a separate project grant and desktop confirmation tied to exact text and target. Recheck access in the query engine. Honor §10.2's prohibition on editor runs using a powerful-login override. Keep results, cancellation, commit and rollback in the desktop app. Never attach to an unrelated pending transaction or retry after an uncertain outcome.

## Experiment and release gates

Use a stub that returns a distinctive column and records request types and offsets without source text. Record editor build, OS, plugin combination, observed popup and resulting source. Run the recovered v2.2 tests before committing to a host API.

| Tests | Evidence required |
|---|---|
| S1–S2 | Registration and document updates with normal PHP support active |
| S3–S6 | Automatic, manual and dot completion in all four PHP forms, with bundled SQL support on and off in an isolated profile |
| S7–S9 | Correct escaped edit, repeated filtering, visible stale state, diagnostics and hover |
| S10–S11 | Record features lost when bundled support is off. Prove WSL routing and isolation between two distributions with identical paths. |
| S12 | Repeat relevant popup, edit and status tests in VS Code, including multi-root and WSL |
| Real project | Unmodified builder examples, navigation, rule change while popup is open, disconnect, database recreation and preview cancellation |

Release per editor and file type. Start with SQL and explicit completion, then verified automatic PHP completion, then navigation and preview. Keep unsupported paths disabled. Passing a synthetic fixture alone does not establish support for the user's builder.

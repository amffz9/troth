# Troth

A desktop browser for database structure, with a query editor. It shows what is
known, what is stale and what is missing.

This is an early version, for SQL Server, PostgreSQL, MySQL and MariaDB, and
SQLite files. Reading the structure changes nothing in a database. Your own SQL runs only when you press Run.

## Download

Windows builds are on the releases page of this repository. `troth.exe` needs no
installation. It is not signed, so Windows may warn you the first time; compare
it with the published SHA-256 checksum. For macOS and Linux, build it yourself.

## Build

You need Go 1.27.5 or later. You do not need a C compiler or Node: the window's
built files are committed under `frontend/dist` and embedded.

A copy of Go may sit in `.tools` in this folder. Once Go is installed on the
system and on the PATH, `.tools` is no longer needed and it is safe to delete it.

Windows:

```
go build -o troth.exe ./cmd/troth
```

For a release build without a console window:

```
go build -trimpath -tags production -ldflags "-H=windowsgui" -o troth.exe ./cmd/troth
```

For local Windows development, use `./build-local.ps1 -Dev` to refresh
`dist/dev/troth.exe`, the shared normal build. Close that copy before
rebuilding it. Launching this normal build records its path for editor helpers.

For parallel manual testing, run `$demo = ./build-local.ps1` and then
`& $demo` in PowerShell. Each invocation builds a demo under
`dist/agents/<id>/` with separate settings, logs and instance name. Keep the
printed path or the variable to reuse that same build. For an isolated editor
profile, point its Troth executable setting at that exact file. Its `editor`
and `mcp` subcommands automatically use the matching demo. This build uses
the embedded `frontend/dist`, so rebuild the frontend first after UI edits.
The normal release and integration test commands remain unchanged.

macOS and Linux, with cgo off:

```
CGO_ENABLED=0 go build -tags purego -o troth ./cmd/troth
```

Without `-tags purego` and without cgo, the build stops with
`requires_CGO_ENABLED_1_or_build_tag_purego`. These builds compile but have
not yet been run on a Mac or on Linux.

The window uses the system web view. On Windows that is WebView2, which comes
with Windows 11 and current Windows 10. Pages are served inside the process
through the web view, so Troth opens no network port.

Once a day Troth asks GitHub for the list of its releases and says when a
newer one exists. It sends nothing about your connections or databases and
installs nothing. Turn it off in Settings, About, which also shows the version
and the commit a copy was built from. With `--demo` Troth never checks.

## Run

```
troth
```

Troth uses the real core: it reads your saved connections and connects to
their servers, or opens their files, when you ask it to. Each connection is
opened only by the adapter of its own engine.

By default, Troth checks every database it may use and reads its names in
the background, three databases at a time. The details of an object are read
when you open it. **Read all details**, in a database's menu, reads the
columns, defaults, checks, indexes, keys and source of every object of that
database, so you do not have to open each one. The status line shows how far
it is and lets you stop; what was read until then stays, and running it again
reads only what is missing or out of date.

A connection has three settings that do not depend on each other:

- **Read-only** is on for a new connection: Troth then sends only statements
  that read. Turn it off to let queries change data. A single database can
  have its own setting, from its menu or in the connection form.
- **Refresh the catalog** when you come back to Troth, or only when you ask.
  Catalogs at least five minutes old are read again. This reads structure
  only and never runs your SQL again.
- **Tag** is a word of your own, such as `live` or a client's name. It is
  shown beside the connection, and a database can have its own. Tags and
  colours decide nothing.

The form starts with the **engine**: SQL Server, PostgreSQL, MySQL or MariaDB,
or SQLite. Changing it fills in that engine's port, unless you typed one. A
SQLite connection is a file: give its whole path, or choose it with
**Browse…**. It has no address, login, password or certificate. Troth opens
the file and never creates one.

SQL Server means SQL Server 2012 and later, and Azure SQL Managed Instance.
Azure SQL Database is not supported yet: it has no `USE` and lacks a catalog
view that Troth knows a database by, and Troth says so when it meets one.

For SQL Server on Windows, select **Windows authentication** to connect with
your current Windows account. The server must grant that account access.
Saving this choice removes the previous SQL password for that connection.

For SQL logins, check **Save this password** to store a new password.
Leaving the field blank when editing the same account preserves a saved
password. Use **Remove saved password** and save the connection to delete it.
Typing a replacement without checking the box removes the previous saved
password and keeps the replacement for this session only.
The certificate policy still applies. Use the server's DNS name for Kerberos.

Two more settings are off unless you choose them:

- **Disconnect when not used** ends the connection after so many minutes in
  which you asked nothing of it. It never does while a query runs, a
  transaction is open or a changed row waits for a commit. A saved password
  stays saved, and connecting again needs no password.
- **Keep the texts of its queries** is on: turn it off and no text of that
  connection's query tabs is written to disk.

Settings from before these existed are converted when Troth starts: dev and
staging allow changes, live and unset are read-only, catalogs refresh where
they did before, and the old word becomes the tag. The earlier file is kept
as `state.v1.json` beside `state.json`.

Right-click a connection and choose **Choose databases…**, or open
**Connection settings → Databases**. Enable **Only show and automatically
load selected databases**, check the databases you want, then save.
Explorer hides unchecked databases immediately on save. You can select
them again from the same list. Search narrows the bulk selection buttons
to matches. With no selection the connection stays visible with no databases.
If the login cannot list a database, you can enter its exact name manually.

For the previous behavior, check **Keep unselected databases visible in
Explorer**. Only the selected catalogs load automatically, including on
refresh when Troth regains focus. Neither setting restricts SQL access,
closes tabs or changes MCP approvals. Manage those approvals in Settings
under AI assistants.

```
troth --demo
```

`--demo` shows made-up data covering every state the window can show, and
connects to nothing. The title and the top bar then say "demo data". Troth
never falls back to the demo data: if the real core cannot start, Troth stops
and says why. On Windows the message appears in a window of its own; if a
settings file is damaged, the message gives the file's full path.

Only one copy runs per user. Starting a second copy brings the first window
forward. The demo and the real program count separately.

Settings live in `%AppData%\Troth` (Windows), `~/Library/Application Support/Troth`
(macOS) or `$XDG_CONFIG_HOME/troth` (Linux). Logs live in `%LocalAppData%\Troth\Logs`,
`~/Library/Logs/Troth` or `$XDG_STATE_HOME/troth/logs`. Both folders are
readable only by you.

## Queries

Ctrl+Q in the explorer opens a query for the database, or for the table under the
cursor. Alt+Enter on a table shows its first rows. Ctrl+Enter runs the text, or
only what is selected. Ctrl+Alt+Enter runs the statement at the cursor.
Opening a second preview keeps the first tab when it has a pending run,
an edit or an open transaction.

- **Suggestions** come from the structure Troth has read; nothing is sent for
  them. `Database.schema.Table` works across the databases of a connection, and
  an alias counts with or without `AS`. Where Troth is not certain it offers less
  and says why; Ctrl+I shows the reasons. Alt+Enter writes a `*` out as the
  names of its columns, each with its table where the query has several.
- **Rows:** a run returns the first 500 rows of each result and says whether more
  exist. "Run again" repeats the query with a higher limit, up to 100,000 rows.
  With the grid focused, Ctrl+F opens find, filter and sort for rows already
  loaded in the window. Sort uses the marked column. Row numbers refer to the
  original result. Reset returns to the original order and all rows.
  Drag a column edge to resize it. The details button above the row numbers
  shows the marked value and indicates when only its beginning is available.
  F2 edits a cell. Shift+Enter adds a line. Enter leaves an unchanged cell
  alone. Use the cell menu to choose NULL or empty text explicitly.
- **Changes** open a transaction, which you commit or roll back. Closing the tab
  asks first. Closing Troth asks too. Losing the connection rolls it back. You can
  also choose to keep each change at once, or to open a transaction before every
  statement, also one that reads. MySQL and MariaDB keep many schema changes
  immediately. Troth blocks starting another transaction over pending edits
  in the protected modes because that would commit the edits. A `COMMIT` in your own text counts as yours.
  Troth does not send a text that goes on changing after it in the same batch,
  because that would be kept without asking. A rollback does not take back what
  `NEXT VALUE FOR` or an identity column has counted.
  Whether a statement changes anything is judged by its text. A `SELECT` that
  calls a function of yours which writes looks like a read. On PostgreSQL
  Troth sends a read that calls anything inside a transaction and asks the
  server afterwards whether it wrote: if not, the transaction ends unseen, and
  if so, it stays open for you to commit or roll back. MySQL and MariaDB
  cannot be asked that, so there what such a function writes is kept at once;
  for such work choose the transaction before every statement.
  On PostgreSQL the server says which table it read a result from, and Troth
  goes by that: rows of a table written without its schema can be changed
  whatever the session's `search_path` is. If that table is not among the
  names Troth has read (one made since, or a temporary one), the rows are
  shown and not changed, so no change can reach another table of that name.
  On SQL Server a table written without its schema is the one in the default
  schema of whom the session acts as, or else the one in `dbo`. Before a row
  of such a table is changed, Troth asks the session which table the name
  means, and sends nothing if it is not the one whose rows it shows.
- **In a read-only database** only statements that read are sent, judged by
  the engine's own reading of the text; what Troth cannot place with certainty
  is refused. You can run reads without approving the session. The query bar
  warns if the login can write or its permissions are unknown. On PostgreSQL, MySQL
  and SQLite the session is also opened read-only at the server, and set so
  again before every batch; the query bar says which of the two holds. Troth
  cannot see what a function or a trigger does, so the safe way is a login
  that can only read.
- **Other databases of the server** can be named in full, such as
  `Archive.dbo.Orders` on SQL Server or `archive.orders` on MySQL; a
  PostgreSQL or SQLite session reads its own database only. Reading them is
  the server's to allow. A text that
  names a read-only database may only read, even from a database that allows
  changes.
- **Text is kept** in `queries.json` in the settings folder, also of the 50 tabs
  closed last. Removing a connection leaves its query texts in history. Turn
  saving off in Settings before entering sensitive text. If history cannot be
  read, saving pauses for the session. Copy any new work before restarting.
  A damaged history file is kept separately as `queries.damaged.json` and
  automatic saving stays off after recovery. Results are never written to disk.
  "Forget saved queries for this connection…", in the connection's menu and
  form, forgets the texts of its closed tabs and closes its open ones without
  keeping them, after saying how many; other connections' texts stay. A tab
  with a running statement or an open transaction stays open.

A statement you run that changes structure (`CREATE`, `ALTER`, `DROP`,
`sp_rename`, MySQL's `RENAME TABLE`) updates the tree, open object pages and
suggestions without a refresh: once it has run without error, and inside a
transaction only after you commit (a rollback changes nothing). Troth reads
again the names of that database and the objects the statement names that it
holds or shows, nothing else. On SQL Server any other `EXEC` reads the
names again. What a procedure, a function or dynamic SQL changes inside a
table, and changes made by other programs, still need Refresh, or come back
with the window when the catalog refreshes on focus.

Troth reuses a catalog connection per database and releases it after about
ten idle minutes. Each query tab reuses its own session to preserve temporary
tables and transactions. Catalog cleanup leaves query tabs alone. Open
sessions can prevent a rename, drop or restore. Disconnect first if you need
to release them immediately.

## Editors

The VS Code extension in `editors/vscode` and the JetBrains plugin in
`editors/jetbrains` (and other plugins that speak
`internal/editor/README.md`) get names for SQL files and SQL in the strings of PHP, Java, Kotlin, C#, JavaScript, TypeScript, Python and Go
from the database a folder is bound to. Nothing is run for an editor, and
nothing an editor sends approves anything. When an editor asks to use a
folder, or a database for some files and folders of it, a strip above the page says so wherever
you are; **Review in Settings** opens the **Editors** section, where you
choose the connection, the database and any further databases of the same
connection, or dismiss the request. Approved folders are listed there with
their database, the aliases of their `.troth/scope.toml`, files and folders that
have a database of their own, and a changed rule file to review before the folder
gets names again. Press a database there to choose another: type a part of its
name and press Enter. It takes effect at once, and **Undo** takes it back.
Databases that are often used together can be saved as a group and ticked at once.
In the editor, right-clicking a file or folder offers the databases that are
approved for it, with no trip to Troth.

Each editor has Troth in its side bar: the Troth icon in VS Code's activity
bar, and the Troth button on the right side of a JetBrains IDE. It lists the
folders of the project with the database each one uses, and from there you
choose another database, connect or disconnect a folder, start Troth or open
its window. Opening it starts nothing and connects to nothing.

With the cursor at the `*` of `SELECT *` or `o.*`, the lightbulb writes it out
as column names, also in SQL inside the strings of a program: Ctrl+. in VS
Code, and Alt+Enter, "Troth: Write * out as column names", in a JetBrains IDE.
Nothing is written where Troth does not know every column.
 Removing a folder, there or with "Disconnect this folder"
in the editor, takes its names away at once. Approvals are kept in
`editor-grants.json` in the settings folder.

Troth runs in the background, and its window need not be open. Closing the
window leaves the connections open and Troth's icon by the clock (in the menu bar
on a Mac), which opens the window again or quits. Windows 11 puts new icons
behind the ^ arrow; drag Troth's out to keep it in view. To have Troth end with
its window, turn that off in Settings > Background. The window is a process of
its own, so `troth.exe` is listed twice while it is open; if the window fails,
connections, editors and assistants go on.

**Start Troth when I sign in**, in the same place, is off until you turn it on
(Windows only so far). Troth then starts with its icon alone; the icon, or
starting Troth as usual, opens the window. The entry follows `troth.exe`: after
you move it or go on with a newer one, start that once by hand. `troth
--background` starts Troth the same way.

If you start a newer `troth.exe` while an older one runs, it asks whether to
quit the older and take its place. A Troth from before this was added cannot be
asked; quit it from its icon first.

**Connect by itself** in a connection's
settings goes further: an editor with the plugin then also starts Troth, without
its window, so opening the editor is all it takes. That needs a saved password,
or a login that has none. An older Troth cannot read the settings while
it is on; turn it off before going back to 0.6.0.

## Assistants (MCP)

An AI assistant can read the database structure Troth already holds, through
the Model Context Protocol. It is off by default. When it is on, an assistant
sees only the databases you approved one by one: their names, columns, keys,
indexes, foreign keys, triggers and the definitions Troth holds, each with how
fresh it is. It cannot run SQL, sees no rows, query texts, passwords, hosts,
logins or file paths, and nothing it asks makes Troth connect or read. If it
asks about an object whose detail Troth has not read, it is told to ask you to
open it in Troth, or to use **Read all details** on the database's menu, which
reads everything of that database in one go.

Turn it on under **AI assistants (MCP)** in Settings (Ctrl+, or "AI
assistants (MCP)…" in Ctrl+Shift+P). There you approve databases one by one,
or stop sharing one; a database's menu also has "Share with AI assistants".
The section lists the assistants connected now, with the name each gave
itself, since when, how many calls it made and the last tool it used; "End
session" closes one, and that assistant does not come back until it is
restarted. While MCP is off the section says since when and why. The switch
and the approvals are kept in `mcp-permissions.json` in the settings folder;
`--demo` keeps them in memory only. An approval holds for the database as
Troth remembers it: if another database is accepted under the same name, it
must be approved again. Turning MCP off ends every session.

Point the assistant at `troth mcp` (add `--demo` to reach `troth --demo`).
**Set up an assistant**, at the end of that section in Settings, copies the
command for Claude Code or the entry for an `mcpServers` file, with the path of
your `troth.exe` filled in. By hand, in a client that reads an `mcpServers`
file:

```json
{
  "mcpServers": {
    "troth": { "command": "C:\\path\\to\\troth.exe", "args": ["mcp"] }
  }
}
```

In Claude Code, one command does the same:

```
claude mcp add troth -- C:\path\to\troth.exe mcp
```

From WSL, give the Windows program by its Linux path, such as
`/mnt/c/Tools/Troth/troth.exe`. Keep `troth.exe` in a folder whose name does not
change, and put each new version there: a release unzips into a folder named
after its version, and an assistant set up with that path loses Troth at the
next update.

`troth mcp` opens no window and may start before Troth: until Troth runs, each
tool call answers "Troth is not running." The tools are `list_databases`,
`list_objects`, `describe_object`, `get_definition`, `search`,
`find_relationships`, `find_uses` and `suggest_sql`; `internal/mcp` describes them and the
protocol.

An assistant names a database by the handle `list_databases` gives, or by its
name while only one shared database has it. Objects can be named as SQL
writes them: `Orders`, `dbo.Orders`, `[dbo].[Orders]` or `Billing.dbo.Orders`.
A name that is not found comes back with the close names of that database.
`search` takes several parts of a name, in any order, parted by spaces, `%` or
`*`; Search objects (Ctrl+K) in the window does too. `describe_object` and
`get_definition` take up to eight names in one call; a wrong name gets its own
error, and the others are still answered.

`find_uses` says what a change to an object, or to one of its columns, could
break: the foreign keys that point at it, and the views, procedures, functions
and triggers whose text names it, with line numbers. The foreign keys are
exact. The rest is a match by name: comments and text literals do not count,
and dynamic SQL is not seen. Only definitions Troth holds are searched, and
the answer says how many it does not hold.

An assistant can also suggest a query for a database you share
(`suggest_sql`). It waits at the top of Troth's window, with the assistant's
name and its reason, until you open or dismiss it. Opening it makes an
ordinary query tab, marked as suggested. Nothing runs unless you run it, and
the assistant is not told whether you did or what came back. At most 10 wait
at a time, in memory only; they are dropped when you stop sharing the
database, turn MCP off or quit Troth.

## Changing structure

A table's page and menu offer "Add column…", "Change…" and "Delete…" on a
column, "Add index…", "Add foreign key…", "Add primary key…", delete on keys
and indexes, "Rename…" and "Delete table…". A schema or database offers "New
table…". Each is also in Ctrl+Shift+P.

- **Review comes first.** The page shows the database and connection, the
  warnings about data that could be lost, then the whole script. Nothing is
  sent before Run. Every plan can be copied or opened in a query tab.
- **Run** happens on every engine for plans marked direct, and only where
  changes are allowed; scripts that rebuild a table stay scripts to copy. The
  steps that can share a transaction share one (with `XACT_ABORT ON` on SQL
  Server); MySQL keeps each statement as it runs, so a later failure leaves the
  earlier steps done (partly committed). The run is refused if the table
  changed after the plan was made: SQL Server and PostgreSQL check under a
  lock in the first step, SQLite reads the table again once it holds the
  file's write lock, MySQL just before the first statement. Plan again. A plan
  runs once.
- **The outcome** is refused, rolled back, committed, partly committed, or
  unknown when the connection was lost at the end. Unknown is never retried:
  look at the table first. After a run the table and the names are read again.
- **A reverse script** is offered only where nothing would be lost. It is not
  an undo: it runs as a new change.
- **Script only:** adding identity to a column, a default constraint whose name
  Troth could not read, and for SQLite the changes that need the table rebuilt.
  These can be copied or opened in a query tab.

## When the window warns you

What is in order has no word beside it. A word beside a name in the explorer is
something to look at; the line under the explorer says why and offers the next
step. "To look at", at the bottom of the window, lists all of them.

- **certificate refused** on a connection: it is set to "Encrypt and verify" and the
  certificate is self-signed, expired or for another name. "Remember on first use",
  the default, accepts such a certificate.
- **certificate changed** on a connection: the server presents another
  certificate than the remembered one, and no login was sent. SQL Server makes a
  new certificate at every start unless it has been given one, so a restarted
  container causes this. Its page shows both certificates and lets you accept the
  new one. The databases are then compared with the ones seen before.
- **different database** on a database: it has the name of one seen before but is
  not the same one, for example because a container was created anew. Nothing is
  read from it until you open its page and accept it.
- **stale**, in italics: it was read before, and may have changed since.
- **partial**: the login may not see everything, so more may exist.
- **unconfirmed**: the window has not got the current state, and keeps trying.
- A banner across the top says when the program behind the window does not
  answer. What is shown may be out of date until it goes.

## Keys

`Ctrl` is `Cmd` on a Mac. Every menu shows the keys of its entries, and
Ctrl+Shift+P lists every action.

| Key | Action |
|---|---|
| Ctrl+K | Search names. The last line says what was searched and what was not. |
| Ctrl+Shift+P or F1 | Every action, by name |
| Ctrl+1 / Ctrl+2 | Explorer / open page |
| F6 | Next part of the window |
| Ctrl+I | How this is known: evidence, coverage, what a read does not prove |
| F5 or Ctrl+R | Read what is open or selected again |
| Ctrl+F | Find in the text, or filter the explorer |
| Alt+Left / Alt+Right | Back / forward |
| Ctrl+Tab | The tab you were in before |
| Ctrl+Page Up / Ctrl+Page Down | Previous / next tab |
| Ctrl+W / Ctrl+Shift+T | Close the tab / open it again |
| Alt+F1 | Show the open object in the explorer |
| Ctrl+N | New connection |
| Ctrl+, | Settings |

In a query:

| Key | Action |
|---|---|
| Ctrl+Enter or F5 | Run the text, or what is selected |
| Ctrl+Alt+Enter | Run the statement at the cursor |
| Ctrl+F in results | Find, filter or sort the rows |
| Ctrl+Space | Suggest |
| Alt+Enter | Write the `*` at the cursor, or the nearest one on its line, out as column names |
| Tab or Enter | Take the marked suggestion |
| Escape, then Tab | Leave the text. Tab alone indents. |
| Ctrl+Shift+Enter / Ctrl+Shift+Backspace | Commit / roll back |
| Ctrl+2 | Back to the text |

In the explorer:

| Key | Action |
|---|---|
| Arrows, Home, End, Page Up, Page Down | Move, open and close |
| Enter | Open. The next object takes the same tab. |
| Ctrl+Enter | Open in a tab that stays, or a database's overview |
| Shift+Enter | Open the generated DDL or the definition |
| Alt+Enter | First rows of a table, or settings of a connection |
| Ctrl+Q | New query here |
| Ctrl+C | Copy the name (with Shift: the qualified name) |
| Menu key or Shift+F10 | Everything that can be done with it |
| Left / Right on its border | Make it narrower or wider (Shift for bigger steps, Home and End for the limits). You can also drag the border. The width is kept. |

New installations use **Roomy** spacing. Choose **Compact** in Settings
under Appearance to fit more rows on screen. Existing preferences are kept.

## Change the window

```
cd frontend
npm ci
npm run build
```

Run `npm run format` before you commit. `npm run build` checks the TypeScript
and writes `frontend/dist`. Commit the result:
`go build` embeds whatever is there.

The Windows EXE carries its own icon. Go links the committed Windows
resource objects in `cmd/troth` automatically. After changing
`design/troth-knot.png`, run `./build/windows-icon.ps1` from a Visual Studio
Developer PowerShell with Go and the Windows SDK installed. Include the
updated ICO and resource objects with the artwork. The welcome page uses
the 64 px PNG in `frontend/src/knot.png`.

To work on the window in a normal browser, use a development server. It listens
on loopback only and is not in release builds. With the demo core only, which
does not build the real core:

```
go run -tags devserver ./internal/shell/demoserver 127.0.0.1:0
```

With the program itself, which takes the same flags as `troth`:

```
go run -tags devserver ./cmd/troth --demo --serve 127.0.0.1:0
```

Both print `TROTH-DEV-URL http://127.0.0.1:<port>/`.

## Reviewing the window

`frontend/dist` is generated and minified, so do not review it. Read
`frontend/src` instead; `frontend/src/README.md` lists its files in reading
order. Then check that the committed `dist` is exactly what those sources build:

```
cd frontend
npm ci
npm run check:dist
```

It checks the TypeScript, builds into a temporary folder and compares the
result with `frontend/dist`, byte for byte. It fails, naming each file, if
they differ.

## Tests

```
go run ./build/check
```

runs what the files you changed since the last commit can break, side by side,
and says why it runs each part. `-list` only says what would run, `-since
<commit>` also counts what was committed after it, and `-all` runs everything
anew, the editors' own tests included (the JetBrains ones need `JAVA_HOME`).
Go's tests keep their results, so a package that did not change is not run
again. The tests that open Troth's real window run on a desktop of their own
(`build/apart`), so no window appears and nothing takes the keyboard. One test
cannot run there: whether Windows lets the window come to the front. `-front`
runs it on your screen; leave the keyboard alone while it does.

The parts by hand:

```
go test ./...
cd frontend && npm test
```

`go run ./build/apart <command>` runs any command with its windows out of sight,
such as `go run ./build/apart go test ./cmd/troth`.

`npm test` builds the demo development server, runs it and drives headless Edge
or Chrome through a pipe (no debugging port). It skips, naming what stays
unproven, when no such browser is installed.

`go test ./cmd/troth` opens the real window with the demo data, checks that no
process in its tree listens on TCP or UDP, and checks that a second copy hands
over. Set `TROTH_SKIP_WINDOW=1` or pass `-short` to skip it.

### Against a real SQL Server

These need Docker and take some minutes. They start their own containers from
Microsoft's SQL Server images, named `troth-test-*` and bound to 127.0.0.1, and
remove them afterwards. They use no other container, no saved connection and no
stored password. Without `TROTH_LIVE=1` they are skipped and say so.

```
TROTH_LIVE=1 go test -timeout 30m ./internal/adapter/mssql ./internal/endtoend
```

`internal/endtoend` joins the real core to a real server and checks what would
mislead you: a different server behind the same address, a restored database, a
restart, a connection that dies during a read.

To test the window itself against a real server, with Node and Edge or Chrome:

```
TROTH_LIVE=1 go test -tags devserver ./internal/endtoend -run Window -v
```

It fills in the connection form, compares a table on screen
with the server's own catalog, then restarts the server and replaces it with a
different one. Set `TROTH_SHOTS=<folder>` to keep a screenshot of each step.

In PowerShell, set the variable first: `$env:TROTH_LIVE = "1"`.

`TROTH_COMPAT=100` with the adapter's tests gives every test database that
compatibility level, as a database has that was moved up from an old server.
Statements the server itself knows can be syntax errors there.

### Other

The credential store test writes and deletes one entry under a service name
starting with `troth-test-`.

To take screenshots of the main screens in both themes:

```
cd frontend && node tests/screens.mjs <folder>
```

To capture the real window on Windows:

```
powershell -File build/window-screenshot.ps1 -ProcessId <pid> -Out window.png
```

## Layout

| Path | What |
|---|---|
| `cmd/troth` | Program entry. `core.go` chooses the core: the real one, or the demo one with `--demo`. |
| `internal/model` | What a database structure is: the types every other part uses |
| `internal/adapter/mssql`, `postgres`, `mysql`, `sqlite` | Read each engine's catalog and run queries on it. The only code that talks to a server or opens a database file. `internal/adapter/engines` gives each connection the adapter of its engine. |
| `internal/core` | Decides what may be shown and what it is called: identity checks, staleness |
| `internal/query` | Runs the user's SQL: query tabs, what may be sent where, results, transactions |
| `internal/sqltext` | Reads T-SQL text, for that gate and for suggestions |
| `internal/complete` | Suggestions while a query is written |
| `internal/config` | Saved connections, what is remembered of databases, the texts of queries, and the log |
| `internal/dialect/tsql` | Writes CREATE TABLE statements from the structure that was read, and plans changes of structure |
| `internal/change`, `internal/dialect/*` | What a change of structure is, its checks, and the plans each engine writes for it |
| `internal/api` | What the core offers the window |
| `internal/mcp` | `troth mcp` and the assistant link: approved databases' held structure, read only |
| `internal/shell` | Connects the core to the window; serves the embedded files |
| `internal/platform` | Credential store, private folders, single instance, shortcut key, a file's identity. All system-specific code. |
| `internal/fakecore` | Made-up core for `--demo` and tests |
| `internal/testkit`, `internal/endtoend` | Throwaway SQL Server containers, and the tests that use the parts together |
| `frontend` | The window: TypeScript, Preact, CodeMirror, Vite. Read `frontend/src/README.md` first. |

Packages with a `doc.go` (for example `internal/shell`, `internal/platform` and
`internal/fakecore`) give an overview and list their files in reading order.

## Licence

MIT, see `LICENSE`. The software Troth contains is listed in `THIRD-PARTY-NOTICES.txt`.

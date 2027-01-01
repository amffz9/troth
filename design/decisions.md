# Decisions made while building

Where the v2.3 design or the workflow review was more complicated, more cautious or more particular to one setup than a general product needs, this file says what was built instead and why. Newest first within each part.

## Connection settings

**Idle disconnect counts what the user asks.** A connection with an idle time ends once that many minutes passed since it connected, since a query of it last began or ended, or since the user last asked it to read (names, an object, a source, Verify, the server list), checked every 30 seconds. Typing in a query tab, completion and automatic refreshes do not count as use. A running statement, a change of a row under way or an open transaction (which holds changed rows not yet committed) keeps it open however long. The password stays in memory as before, so reconnecting asks nothing; an editor or assistant session is not use either.

**Forgetting a connection's query texts closes its open query tabs.** A text that stays in an open tab would be saved again a moment later, so forgetting closes the connection's open query tabs without keeping them (they cannot be reopened either), except a tab with a running statement or an open transaction, which stays and is named in the confirmation. A damaged queries file put aside earlier (`queries.damaged.json`) is not edited; it holds every connection's texts as they were. "Keep the texts of its queries", per connection, leaves that connection's texts out of `queries.json`; the core leaves them out too, whatever the window sends.

**The engine list comes from the core.** The form offers what `Engines` returns, fills in the engine's port until a port is typed, and for a file-based engine shows only the file (with the system's open dialog on the desktop; typed in a browser). Whether a connection has schemas and can name another database arrives with its view (`ConnectionView.Engine`); "Write names as Database.schema.Table" is off, with the reason, on an engine without cross-database names.

**Environments are gone.** v2.3 gave every connection and database one of dev, staging, live or unset, and that word decided whether queries could change data, whether the catalog refreshed by itself, how many databases loaded together and whether MCP could run. Now each of those is its own setting:

- *Read-only* is a checkbox on the connection, on for a new one. A database can have an exception: as the connection, read-only, or allow changes.
- *Refresh the catalog* is "when I come back" or "only when I ask", on for a new connection. It reads structure only.
- *Tag* is free text on a connection or a database. It is shown and decides nothing. Colours decide nothing either, so red is offered like any other colour and the place row no longer turns red.

Format version 1 is converted on start (`internal/config/migrate.go`): dev and staging allow changes, live and unset are read-only, the word becomes the tag, and a catalog that refreshed by default still does. The old file is kept as `state.v1.json`. An unknown version, also a newer one, is refused, so an older Troth never guesses at settings that decide what queries may do.

One thing is not carried over exactly: under version 1 a dev database on a live connection refreshed by itself while its siblings did not. Refresh is now a setting of the connection, so such a database follows its connection.

**Three databases load together on every connection.** v2.3 loaded one at a time when any database counted as live, and the review proposed a separate setting. Catalog reads take no locks that hold up other work and give up after a short wait, so the limit is one constant.

**Reading across databases is allowed.** v2.3 §10.2 refused any reference from a writable database to a protected one, also in a `SELECT`, which stops an ordinary report over two catalogs. Now a text that names a read-only database may only read; a text that changes something and names one is refused, with the reason at the name. Synonyms and dynamic SQL can still hide a reference, as before, and only a restricted login prevents that.

**Login rights are asked once per database and connection, not once per tab.** The check of what a login may do in a read-only database, and the user's permission to run there with a login that can write, are now shared by all tabs of that database until the connection ends.

**Kept as designed:** the rights check before the first run in a read-only database, the statement filter, transactions that wait for a commit, the confirmation before a read-only place allows changes, identity checks on every read, and the three certificate options.

## Engines

**One flag per difference, not engine names.** What the core must know of an engine is on `model.EngineInfo` (`FileBased`, `Schemas`, `CrossDatabase`, `EmptyTables` for PostgreSQL's `CREATE TABLE t ()`). The wording of reads is per engine and per `ReadEvidence.Method` (two-pass or snapshot), so MariaDB, which is read twice, is described differently from MySQL, which is read in a snapshot.

**Overloads keep their bare name.** A PostgreSQL routine's `Object.Name` is its name and its identity arguments are in `Key.Signature`; the views show `name(arguments)`, completion inserts the name. Verify resolves a routine with its arguments, and a name that several listed objects share (a table and a function) is not checked by V3 rather than reported as a difference.

**Verify judges by what the second source can see.** On PostgreSQL `information_schema` leaves out what the login has no rights on and tables without columns: such objects are counted as not compared, and a table whose columns are partly hidden agrees when the columns it shows are ours, in order. On MySQL the "second source" is `information_schema` read again and the findings say so. Column-level grants are not otherwise modelled.

**Evidence that proves less says so.** `DatabaseEvidence.Note` carries one sentence (PostgreSQL's address-based GUID, MySQL's and MariaDB's name-based ones, SQLite without a file identity) and makes the strength "limited". It is never compared.

**Without TLS the password is never sent.** Under trust-unverified a server without TLS is still logged in to, but PostgreSQL then accepts only SCRAM or no authentication (`require_auth=!password,!md5`), and MySQL/MariaDB is given an RSA key whose private half was never kept instead of asking the server for one, so `caching_sha2_password` after a cache miss and `sha256_password` are refused (the refusal says why) while `mysql_native_password` and `client_ed25519` still work. Over TLS with an unverified certificate the password can still reach whoever holds that certificate; only verify and pin prevent it.

**Generated DDL is written in the engine's words.** MySQL and SQLite tables show the text the engine keeps (`SHOW CREATE`, `sqlite_schema`); PostgreSQL tables get a `CREATE TABLE` written by `dialect/pgsql`; sequences are still not written on any engine.

## Changes of structure

**No proof of the lock by a competing change.** X4 asked that a run show its lock holds by having another session try a change and fail. The run takes the table with `TABLOCKX, HOLDLOCK` in its first step, inside the transaction, and checks the object's id, creation and modification stamps there; a second session adds nothing a user could act on and would itself need rights and a connection.

**No separate approval ledger.** A plan is kept in memory only, at most 50, each for 30 minutes. It runs once: Run takes it out of the list first. It is tied to its database by the profile, the database id, the session and generation of the connection it was planned under, and the table's key and modification stamp, which are read again inside the transaction. Any difference refuses the run and offers planning again.

**Plans run on every engine, checked as each engine can.** Plans marked direct run on all four engines. Changes that need a table rebuilt (SQLite), adding identity to an existing column, and dropping a default constraint whose name was not read are scripts without Run on every engine. The unchanged-table check: SQL Server and PostgreSQL in the first step under a lock (PostgreSQL: the `pg_class` row version and the columns' names, types and nullability); SQLite by reading the table again after `BEGIN IMMEDIATE`; MySQL by reading it again just before the first statement, which leaves a moment in which it can still change, since MySQL has no transaction around DDL.

**A reverse script is not an undo.** It is offered only where the change loses nothing, is written as a new change, and runs like any other text.

## Queries on the other engines

**A query that changes structure is followed by a targeted read, not a reload.** The text that ran is read per engine for `CREATE`, `ALTER`, `DROP`, `SELECT INTO`, `sp_rename` and `RENAME TABLE` (only statements before the first error count); the core then reads the names of each database they changed once and the detail and source of the named objects it holds or shows, through the usual gates, coalescing a script into one read per object. It happens at once in autocommit and on MySQL, after Commit inside a transaction, never after a rollback, and after a run whose end is unknown. Another `EXEC` on SQL Server reads the names only; dynamic SQL, procedures, functions, triggers, `DO` and `CALL` that change a table, and changes made by other programs are not detected: Refresh and refresh-on-focus cover those.

**MySQL row edits write literals, not parameters.** The MySQL adapter sends parameters as user variables, which carry the session's collation and fail (1267) against columns of another; literals compare by the column's own. Parameters the user writes still go as user variables; a text value takes the character set and collation of the session's database, so it compares with that database's columns, and only a column given another collation can still meet the error.

**MySQL counts changed rows, not matched ones.** An update is counted first with `SELECT COUNT(*) … FOR UPDATE` in the same transaction, so that writing a value a row already holds still counts as one row.

**Names are qualified simply.** Completion writes PostgreSQL tables always with their schema, since the session's search path is not known; MySQL with the database only for another database; SQLite tables of the file itself (main) only. Provenance assumes PostgreSQL's search path is the default schema and `public`.

**Backslashes on read-only databases.** A MySQL or PostgreSQL string with a backslash is refused on a read-only database: whether it escapes depends on the server's settings, so where the string ends is not certain.

**SQLite needs no re-assertion before each batch.** Its read-only session is opened `mode=ro`, which cannot be undone from SQL; `query_only` and the authorizer are further layers.

## Without the window

**Troth runs in the background, and the window is a view onto it.** Closing the window leaves Troth running, whether or not an editor uses it. Its icon, the program's own, stands in the notification area (the menu bar on a Mac) as long as it runs, also beside an open window, so there is one place to look for it; its menu opens the window or quits. The first time, the page explains this before it closes and offers to quit now and always; Settings › Background has the same choice.

**The window is a process of its own.** `troth.exe` runs twice: Troth itself owns the core, the settings, the links of editors and assistants and the icon; it starts `troth window` for the window, which holds nothing but its page. The library for the window ends its process on some errors of the web view, and that used to take every connection, transaction and editor with it. The two talk over the window's own standard input and output (`internal/shell/link.go`), so there is no address to protect, no handshake and no version to compare: Troth starts only its own file, and refuses once that file was replaced. This is not yet the daemon that plugins bring along (`daemon-and-native-plugins.md`, 3B), which needs all of those.

**A window that crashes ends its queries as closing it does.** An open transaction would go on holding locks with nobody to end it. A change of a table's structure stops as well, for nobody is there to read its outcome; closing the window during one asks first. The user is told in a message box, since no window of Troth is there. If Troth itself ends, its window stays, says so, and can still be read and copied from.

**The window comes forward by permission.** Windows lets only the program the user works with put a window in front. So a second `troth.exe`, and the icon, pass that on before they ask for the window (`platform.LetOthersComeForward`).

**Starting at sign-in is the user's to turn on.** Troth is a portable file, and nobody expects one to add itself to what Windows starts. The entry is a value in the user's own Run key with `--background`. Each start of the real program lets an entry that is there point to itself, so the copy used last is the one that starts; an entry is never made by that. What the user turned off in Windows' own list of startup apps counts as off.

**The program keeps how it goes on without a window, not the page.** It acts on that when no page is open. "Closing the window quits Troth" therefore also counts for a Troth that started at sign-in. The page hands over once what an older Troth had it keep.

**A newer Troth asks before it takes over.** The program is a single file and runs all day, so a newer one is mostly started while an older one runs, and used to bring only that one's window forward. The running copy writes its version, commit time and an ID of its own to `running.json`; the request to end names that ID, so only the copy the user was asked about ends; a second copy that is newer asks, tells the first to end, and waits for its place. The first ends as "Quit Troth" does, with the question about an open transaction. A copy that leaves no such note is taken for an older one, which would not understand; the user is told to quit it.

**A Troth that only an editor started leaves with it.** Nobody asked for that one to stay, so it ends two minutes after the last editor or assistant has gone, unless its window was opened meanwhile.

**Windows decides where the icon stands.** Windows 11 puts every new icon behind the ^ arrow, and a program is not to bring its own out. So the page says where it is, and a button opens the Windows settings for it. Windows remembers the choice for each path of `troth.exe`: a build in another folder starts behind the arrow again. On Linux the desktop has to show such icons (StatusNotifierItem); GNOME does so only with an extension, and starting Troth again opens the window there.

**Queries end with their window.** Without a window nobody can answer a question, look at a result or see that a transaction holds locks. So closing asks as before, and then ends every query tab; the texts come back with the next window. "Quit Troth" in the menu ends all at once.

**One choice makes the editor enough: "Connect by itself".** Names need a connection, and nothing an editor sends may connect. So the user says it once, for a connection, in Troth. That choice also lets an editor start Troth, because starting a program that has no connection would give no names. A Troth started by an editor shows its window only if nothing connects by itself. It is started once for each opening of an editor and never after it was there: whoever quits Troth has quit it.

## Editors

**What an editor asks to show is kept until it is shown.** It is not an ordinary event: a window that starts or lost contact skips those. Up to 16 requests wait in memory, two minutes at most, until the window confirms each by its number. When there is no window, one opens.

**A file can ask for its own database.** `troth/requestBinding` with a document asks for that file alone and is shown as such ("VS Code wants a database for reports/daily.sql in C:\work\shop"). Approving it in a folder that is not approved yet also approves the folder, with the same database as its default, rather than keeping a second kind of grant without a default; the request says so before it is approved.

**An editor may take its own access away.** `troth/disconnectFolder` revokes the folder's grant and drops its requests at once, without asking in Troth: removing access cannot widen anything. It can name only the editor's own workspace folders.

**An editor may choose among what is approved.** `troth/choose` gives files and folders one of the databases approved for their root, without asking in Troth, because no name comes out that the user had not approved for that folder. It offers whole targets only: a further database is not a choice, since "also Archive" was approved as a place to read names from, not as the default of a file. What drops out of use stays on the menu until the user removes it in Troth.

**A personal choice beats a shared rule, except the one for the whole folder.** A choice for a file or a subfolder is the more deliberate one, made on this computer. A choice on the root itself only stands in for its default, or it would switch the whole rule file off.

**The grants file keeps version 1 until it needs version 2.** Only folder choices and kept choices need the new format, so whoever makes none can go back to an older Troth. The last version 1 file is kept beside it as `editor-grants.v1.json`.

**Databases change in place.** In the Editors settings a folder is one card: each place in it stands beside the database it uses, and pressing that opens one list over the databases of all connections. A choice takes effect at once and can be undone from the message about it; only removing a folder asks first, since it forgets what was chosen. A request keeps its choice until Approve is pressed. Groups of databases are the window's own, a copy to tick from; they approve nothing. A request is shown as a strip above the page, not a dialog, and "Later" puts it away until another one comes.

**Busy is refused, not queued.** An editor gets at most 8 requests answered at a time, as MCP does; the ninth is refused at once (-32803) rather than waiting, so a runaway client holds neither goroutines nor its own cancellations behind a queue. Documents beyond 512 or 64 MiB together are forgotten, as one Troth and the editor disagree about.

**The demo keeps its approvals apart.** `troth --demo` keeps editor grants in `demo/editor-grants.json` under the settings folder, so made-up connections never appear among the real approvals; the window's demo server keeps them in memory only. Both show a made-up approved folder and two requests to look at. MCP's demo keeps its approvals in memory; the editor demo keeps a file of its own because the VS Code integration test approves its folder by writing that file before it starts.

## MCP

**The settings show each session's count and last tool, not its call list.** The core keeps a session's latest 100 calls; the section "AI assistants (MCP)" shows the client's name and version, since when, the number of calls and the last tool with its time, which is what the review asked for. The window offers every database the connections list for approval; the core refuses one whose identity it cannot confirm, with the reason.

**Assistants get fixed words, not the core's reasons.** A state's reasons can name another database or quote a server, so an assistant gets one fixed sentence per state, none for a database Troth cannot confirm, and a fixed sentence for any problem other than "no names held". A connection is named by its label unless the label holds its host, TLS name or file; then by its tag, else by a name made from its id (`api.MCPConnectionName`). Revoking, turning MCP off and ending a session return only once no answer that passed its check is still being written.

**The demo's approvals stay in memory.** `troth --demo` shares the settings folder with the real program, so its approvals of made-up databases are not written to `mcp-permissions.json`. The demo server (browser tests) adds one made-up assistant that connects whenever MCP is on, over an in-process pipe, and never again once its session is ended, as `troth mcp` behaves.

**Approval replaces the live stop.** v2.3 §10.5 turned MCP off across the tool whenever a live or unset database was open, and allowed only databases approved as dev. Environments are gone, so now: MCP is off by default; when on, an assistant sees only databases approved one by one, each approval a deliberate act in the window, held for the database as remembered then (another database accepted under the entry, or one Troth cannot confirm, gives nothing until approved again). A database's read-only setting does not matter, because nothing can be run or changed through MCP: the tools give held structure only, never rows or SQL, and never make Troth connect or read.

**An assistant may name things loosely; what it may see stays exact.** A database is found by its handle, or by its name while one approved database alone has it; an object by its name as SQL writes it, with schema, brackets, quotes or this database's name in front. Every other database name gets the one refusal, approved elsewhere or unknown, and a name with another database in front gets one fixed sentence, so looseness tells nothing about what is not shared. A name that is not found is quoted back, so a call with two names shows which was wrong, with up to five close names from that same database. Constraints are in the name list but are listed only when asked for by class: they outnumber tables and filled the first page. `search` lists under coverage only the databases that were not searched or are not current, and counts the rest.

**Several words in a search, for the window too.** A search of several words, parted by spaces, `%` or `*`, fits a name that holds them all (`model.MatchName`). It is one rule for the assistants' `search` and the window's Search objects, so a person and an assistant find the same things; a name that itself has a space is still found as written, and ranks first.

**"Connected" means a session is open.** At least one `troth mcp` has completed the hello on the MCP link. The window lists sessions (client name and version from `initialize`, since when, calls, last tool) and can end one; an ended session does not reconnect until the assistant restarts it. Turning MCP off ends every session and refuses calls still being answered; the state says what stopped it. Calls are counted per session in memory only.

**One transport with the editor link.** `troth mcp` reaches the program over the editor link's user-only pipe or socket, as a separate endpoint `<instance>-mcp`, so no platform code was added. The switch and approvals are in `mcp-permissions.json` beside `editor-grants.json`, not in `state.json`.

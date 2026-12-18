# Decisions made while building

Where the v2.3 design or the workflow review was more complicated, more cautious or more particular to one setup than a general product needs, this file says what was built instead and why. Newest first within each part.

## Connection settings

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

## Changes of structure

**No proof of the lock by a competing change.** X4 asked that a run show its lock holds by having another session try a change and fail. The run takes the table with `TABLOCKX, HOLDLOCK` in its first step, inside the transaction, and checks the object's id, creation and modification stamps there; a second session adds nothing a user could act on and would itself need rights and a connection.

**No separate approval ledger.** A plan is kept in memory only, at most 50, each for 30 minutes. It runs once: Run takes it out of the list first. It is tied to its database by the profile, the database id, the session and generation of the connection it was planned under, and the table's key and modification stamp, which are read again inside the transaction. Any difference refuses the run and offers planning again.

**Only SQL Server plans run.** PostgreSQL, MySQL/MariaDB and SQLite plans are written and tested as text, and can be copied or opened in a query tab. Changes that need a table rebuilt (SQLite), adding identity to an existing column, and dropping a default constraint whose name was not read are scripts without Run on every engine.

**A reverse script is not an undo.** It is offered only where the change loses nothing, is written as a new change, and runs like any other text.

## MCP

**Approval replaces the live stop.** v2.3 §10.5 turned MCP off across the tool whenever a live or unset database was open, and allowed only databases approved as dev. Environments are gone, so now: MCP is off by default; when on, an assistant sees only databases approved one by one, each approval a deliberate act in the window, held for the database as remembered then (another database accepted under the entry, or one Troth cannot confirm, gives nothing until approved again). A database's read-only setting does not matter, because nothing can be run or changed through MCP: the tools give held structure only, never rows or SQL, and never make Troth connect or read.

**"Connected" means a session is open.** At least one `troth mcp` has completed the hello on the MCP link. The window lists sessions (client name and version from `initialize`, since when, calls, last tool) and can end one; an ended session does not reconnect until the assistant restarts it. Turning MCP off ends every session and refuses calls still being answered; the state says what stopped it. Calls are counted per session in memory only.

**One transport with the editor link.** `troth mcp` reaches the program over the editor link's user-only pipe or socket, as a separate endpoint `<instance>-mcp`, so no platform code was added. The switch and approvals are in `mcp-permissions.json` beside `editor-grants.json`, not in `state.json`.

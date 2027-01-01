# Towards a full development tool

Status: agreed order of work after 0.7.0, from the first real use of `troth mcp` by an assistant (eight small dev databases, one MySQL and seven SQL Server) and what was asked for afterwards. Nothing here is designed in detail yet; each step gets its own plan when it starts.

## What is wanted

- Troth is one tool for daily database work, from its window, an editor or an assistant alike.
- **Few questions.** One deliberate opt-in that then holds, not a prompt each time.
- **Assistants may run queries**, by opt-in for a connection, perhaps narrowed to databases or tables.
- **The editor plugins feel native** and can stand in for the IDE's own database tool: run a query, show its results, and a button in the side bar that brings Troth up.
- **Words are short.** What an assistant or a person reads says what it needs to, simply, and no more.
- Most of the work is polish.

## Order

| # | Step | Why here |
| --- | --- | --- |
| 1 | **Small fixes for assistants**: names as SQL writes them, a database by its name, which name was wrong and close ones, words and wildcards in `search`, shorter answers, setup from WSL. | Done. Cheap, and every assistant wins. |
| 2 | **Read all details** on a database's menu: every object's detail and definition in one go. | Done. The user starts it, so no rule changes; an assistant then has defaults, checks, indexes and definitions without each object opened by hand. |
| 3 | **Several objects in one call**, and **what uses this** (`find_uses`: views and routines that name a table or column, said to be a match by name). | Done. Most questions are about three to five tables. |
| 4 | **Assistants may read rows**: a setting of the connection, off by default. Always read-only, with limits on rows, size and time, and each query shown in Troth with a stop button. | The largest gain, and the one with rules to settle first (below). |
| 5 | **Suggest SQL** (`suggest_sql`): an assistant hands over SQL, it waits in the window, and opening it gives a tab marked as from an assistant. Nothing runs until the user does it. | Done. Covers the connections an assistant may not query. Nothing comes back to the assistant, not even whether it was opened. |
| 6 | **Approvals as a tree**: connection, then database, each with a level (off, structure, structure and refresh, rows), a database following its connection unless it has its own. | Worth its screen once there is more than one level. |
| 7 | **Editors run queries and show results**, in a tool window of the IDE and a panel of VS Code, with a side bar button. | The side bar entry is there in both editors, with the folders and their databases, and so is "Write * out as column names" on the lightbulb. Running a query needs the query path of step 4 to be shared with editors. |
| 8 | **Compare two databases**, row counts from the catalog, structure as SQL for a whole database. | Useful, and independent of the rest. |
| 9 | **Setup**: a "copy setup command" button for common assistants, a folder that stays the same across versions, signed programs. | The button is there (Settings, AI assistants). Signing matters more once rows can leave. |

## To settle before step 4

1. **What keeps a query reading.** PostgreSQL, MySQL and SQLite give a read-only session. SQL Server has none, so there Troth's reading of the text is all that stands between an assistant and a write, and it does not look inside a procedure, a function or a view. Either refuse what cannot be seen through (`EXEC`, dynamic SQL, `OPENQUERY`, `OPENROWSET`, functions that are not built in), or ask for a login that can only read, or both.
2. **What keeps a query inside what was approved.** Names of other databases are already found in a text and refused; synonyms and views that point elsewhere are not followed today.
3. **Rows go to the assistant's provider.** The setting says so where it is turned on, once.
4. **Rows are data, not instructions.** They are returned as fields, with the notice the structure tools carry.
5. **An assistant's own permission rules** may already allow every Troth tool. The tool therefore exists only for connections that were opted in, and stays off after an update.
6. **Rebuilt dev databases** lose their approval, since an approval belongs to the database as Troth remembers it. A connection may be allowed to keep approvals by name; not together with a lock against sharing rows.

## Tests a query tool needs first

With rows allowed for database A only, each of these is refused or changes nothing: a `SELECT` from database B by full name, by synonym and through a view in A; `SELECT ... INTO`, an `UPDATE` behind a `WITH`, and two statements of which only the second writes; `EXEC` of a procedure that writes, dynamic SQL and a function that writes; a write behind comments, odd spacing or another batch separator; `OPENROWSET`, `OPENQUERY`, `xp_cmdshell` and MySQL's `INTO OUTFILE`; a query that never ends, one of a million rows and one very large cell; the setting turned off while a query runs; the database replaced by another of its name during a session. On each engine.

## Open

- Step 4 is next and is not started: the six points above are the user's to
  settle first, and its tests need each engine running.

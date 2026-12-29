# Plan: editor plugins that belong in their editor, on one shared daemon

Status: proposed, not started. It follows [standalone-extensions.md](standalone-extensions.md), whose milestones 1–4 were released with 0.6.0, and replaces its "Optional project · Independent database access".

## What this is for

1. A database is chosen for any file or folder from its right-click menu, as [SQLScope](https://github.com/amffz9/SqlScope) does for the IDE's own database tools.
2. The editing help of a good SQL editor (expand `*`, fix a name, rename an alias) works in SQL files and in SQL inside strings, in every editor.
3. Trees, menus, shortcuts and results look and act like the editor's own.
4. One background program, the daemon, owns connections, passwords, approvals and transactions. The desktop window and the plugins are its clients.

**Not in this plan:** connections owned by an editor; downloading or installing Troth from a plugin; SSH, containers and other remote hosts; running or changing anything through MCP; Azure SQL Database.

## Words

- **Daemon** — Troth running without a window; the only owner of settings, connections and transactions of one user.
- **Client** — the desktop window, or a plugin, connected to the daemon.
- **Language link** — today's editor link: it carries document text and answers with names. It can never approve, connect or run.
- **Control link** — new: it carries what a user does (approve, connect, run). Only paired clients may open it.
- **Root** — an approved workspace folder. **Target** — a database and the further databases its names may use.
- **Scope** — which target applies to a file, and why.

## Rules that hold in every phase

- [ ] R1. Nothing read from a repository (source, rule files, workspace settings) can approve, connect, run, or choose a program to start.
- [ ] R2. A plugin never holds a database password and never opens a database itself.
- [ ] R3. Typing never runs a statement and never makes Troth connect.
- [ ] R4. An edit is applied only to the document version it was made for, and only after the edited source has been read again and gives the intended SQL.
- [ ] R5. Where something is not known for certain, Troth offers no action or says why. It does not guess.
- [ ] R6. A statement whose outcome is unknown is never sent again.
- [ ] R7. With Troth not running, colours, keywords and functions keep working as in 0.6.0.
- [ ] R8. Every feature passes the "belongs here" checks of phase N in VS Code and in a JetBrains IDE before it is released.

## Phase 1 · Choose a database by right-click

Needs no daemon. The language link must not learn names the user has not approved, so the menu offers what the root's approval already holds; anything else goes to Troth for approval, as today.

**Scope of a folder**

- [ ] 1.1 A root keeps personal choices for its subfolders beside those for single files. A choice covers everything below the folder; the nearest folder wins.
- [ ] 1.2 Order, highest first: personal choice for the file; personal choice for the nearest folder; shared exact rule; shared glob; default of the root. [ASSUMED: a personal folder choice beats a shared rule, as a personal file choice does today.]
- [ ] 1.3 Explain Target names the winning folder and every candidate it beat.
- [ ] 1.4 Renaming or deleting a folder leaves its choice listed in Settings › Editors as "folder not found"; it is never moved to another folder by itself.
- [ ] 1.5 The grants file gets a new format version. The old one is converted once and kept as a backup. An older Troth refuses the new version, as it does today for any unknown one.

**The menu**

- [ ] 1.6 **Troth** in the right-click menu of the project tree, for files and folders, one or many selected.
- [ ] 1.7 It lists the databases approved for the root, grouped by connection, with a tick at the current choice. Choosing the ticked one clears it. A mixed selection shows no tick.
- [ ] 1.8 **Other database…** asks Troth for the selected paths together. Troth comes forward with all of them on one request, approved or dismissed as a whole.
- [ ] 1.9 **Clear choice** says what applies afterwards ("now Billing, from the folder reports").
- [ ] 1.10 The status bar item opens the same menu for the open file.
- [ ] 1.11 **SQL dialect only** sets a dialect for files without a database. It is the plugin's own setting, kept outside the checkout, sent with the plugin's other options and used by the bundled helper too. A database's own dialect always wins.
- [ ] 1.12 **Share with team…** shows the change to `.troth/scope.toml` as a diff and writes it only on confirmation. The changed rules are then reviewed in Troth as any other change.

**Done when**

| Given | When | Then |
|---|---|---|
| Root default Billing, Archive also approved | `reports/` is set to Archive | `reports/a/b.sql` gets Archive's columns, `src/x.sql` keeps Billing's |
| The same, and `reports/a/` set to Billing | `reports/a/b.sql` is opened | It gets Billing's: the nearest folder wins |
| Five files selected, two with their own choice | A database is chosen | All five have it, in one step |
| A database not approved for the root | It is asked for with **Other database…** and dismissed in Troth | Nothing changed, and its name was never sent to the editor |
| A repository with a rule file naming that folder | The checkout is opened | No personal choice changes |

## Phase 2 · Editing help

Written once in the shared language server. VS Code takes most of it through the standard protocol; the JetBrains plugin needs its own small adapter for each kind of action, since it does not use the platform's language-server support.

- [ ] 2.1 An edit may cover several places of one statement, also in several joined strings, and is checked as a whole (R4). Today an edit stays inside one literal.
- [ ] 2.2 **Expand `*`** and `alias.*` to the column list, in the table's order, quoted and qualified as completion does it. Not offered where a table's columns are not fully known and current.
- [ ] 2.3 **Change to …** for a name the warning calls unknown: the closest names that exist, at most three.
- [ ] 2.4 **Qualify** a column with its alias, and a table with its schema or database. **Add an alias** to a table and use it in the statement.
- [ ] 2.5 **Rename an alias** and highlight its uses, within the statement and its scopes. An inner query's alias of the same name is another one.
- [ ] 2.6 Parameter hints for functions and procedures, from held signatures and the built-in lists.
- [ ] 2.7 JOIN from foreign keys: compare what completion offers now with each editor's own, and list the gaps before writing anything.
- [ ] 2.8 INSERT: fill in the column list and matching value places.
- [ ] 2.9 Go to table, search approved names from the editor's own "go to symbol".
- [ ] 2.10 **Format SQL**, last and separate: keeps comments, parameters and values put in by code; refuses a string whose layout it cannot keep.
- [ ] 2.11 In a program file, every action is silent outside SQL, so that the language's own rename and quick fixes are not displaced. Tested beside the TypeScript, Java and Kotlin support.
- [ ] 2.12 Ask the user which features of the built-in database tools are missed, and order 2.2–2.10 by the answer.

**Done when** each action has tests in a SQL file, in a joined string, in a string with a value in it, and with incomplete structure, on all four engines where they differ; and undo takes one step.

## Phase 3 · The daemon

The desktop window moves onto it first. No plugin changes in this phase, so a fault shows in one place.

**Lifetime and ownership**

- [ ] 3.1 The daemon is the installed Troth program started without a window, so there is one thing to install and one version.
- [ ] 3.2 It claims the same single place per user that the desktop program claims today, so an older Troth and a daemon never own the settings together. An older copy that finds the daemon makes it open the window.
- [ ] 3.3 The first client that needs it starts it. Two clients starting at once end with one daemon.
- [ ] 3.4 It ends when no client is connected and nothing runs or waits, after a short grace time. "Client" includes an editor's language link and an MCP session.
- [ ] 3.5 The user can see that it runs, what keeps it running, and stop it, from the desktop window and from a command.
- [ ] 3.6 Logging off, sleep and shutdown end it cleanly or leave nothing half-written.

**The desktop as a client**

- [ ] 3.7 Every call and event of the window goes through the control link. What belongs to a window stays in it: file dialogs, theme, bringing it forward, the question before closing.
- [ ] 3.8 Query tabs belong to the client that opened them. One client's saved tabs never replace another's; today saving replaces the whole list.
- [ ] 3.9 A client that misses events is told to fetch again, as the window is now.
- [ ] 3.10 Large results are read page by page across the link, and a slow client does not hold up another.
- [ ] 3.11 MCP and the language link move to the daemon with their rules unchanged.

**When things go wrong**

- [ ] 3.12 Closing a client with an open transaction asks, as now. A client that vanishes leaves its transaction open for two minutes for it to come back, then the daemon rolls it back and says so at the next start. [ASSUMED: two minutes. Longer keeps locks on the server; shorter loses work to a restart.]
- [ ] 3.13 If the daemon dies, clients say so and reconnect. A statement that was running is shown as "outcome not known" (R6).
- [ ] 3.14 Versions: both sides name theirs. A newer client replaces an idle older daemon, and otherwise says what must be finished first. Nothing is stopped without the user.

**Done when** the full window test suite passes against a daemon in another process; killing either side at each step of a query, an open transaction and a structure change leaves the state above; and start-up is not noticeably slower: measure both and write the numbers here.

## Phase 4 · The control link for plugins

- [ ] 4.1 A separate endpoint from the language link. The language link refuses every control request, tested for each one.
- [ ] 4.2 **Pairing.** A plugin asks once per installation; the user confirms in Troth's own window, which names the editor. The secret is kept in the editor's own secret storage and can be revoked in Settings › Editors.
- [ ] 4.3 Say plainly what pairing does not do: another program running as the same user, or another extension in the same editor, may be able to act as that editor. Pairing stops accidents and repositories, not malware.
- [ ] 4.4 Rights are granted by kind: approve folders, connect, run reads, change data. A plugin starts with the first two.
- [ ] 4.5 A control request is sent only from a user's action in the editor's own UI. It is off in an untrusted workspace.
- [ ] 4.6 With pairing, the menu of phase 1 lists every database of every connection, and choosing one approves it without a trip to Troth.
- [ ] 4.7 Passwords are typed only in Troth's own window. A connection that needs one brings that window forward.
- [ ] 4.8 WSL: the plugin inside a distribution reaches the Windows daemon as it reaches the language link today.

**Done when** a review by someone who did not write it finds no way for a repository, an unpaired process on the link, or an MCP session to approve, connect or run.

## Phase 5 · A native database tree

- [ ] 5.1 VS Code: a tree view of its own. JetBrains: a tool window with the platform's tree.
- [ ] 5.2 Connections, databases, schemas, tables, columns, keys, routines, with Troth's words for what is stale, partial or hidden.
- [ ] 5.3 Loads a level when it is opened. 500 databases and 10,000 tables stay usable, with the editor's own speed search.
- [ ] 5.4 On a table: open, copy the name, insert the name, insert a SELECT, show DDL, use for this folder, open in Troth.
- [ ] 5.5 Follows the open file: its database is marked.
- [ ] 5.6 Editing a connection, its password and its certificate stays in Troth.

## Phase 6 · Run a query from the editor

Reads first. Changing data is a later step with its own review.

- [ ] 6.1 A run mark beside each complete statement in SQL files and strings, in the editor's own style, and a shortcut. Never on save, open or typing.
- [ ] 6.2 Before the first run in a file, show the connection, the database and whether it is read-only. Always show them with the results.
- [ ] 6.3 Values put in by code are asked for and sent as parameters. A statement whose table or clause comes from code cannot be run, and Troth says why.
- [ ] 6.4 The statement goes through the same checks as in the desktop window. Until 6.8 every run is held to reading, also on a database that allows changes, by the means each engine has; where an engine cannot ensure it, the run is refused.
- [ ] 6.5 Stop, time limit, row limit and paging, as in the desktop window.
- [ ] 6.6 Results: in JetBrains the platform's own table in a tool window; in VS Code, which has no grid, a panel that uses its colours, font and keys. [ASSUMED: two grids are worth it, since one shared web grid would feel foreign in JetBrains.]
- [ ] 6.7 Copy, export, and **Open in Troth** with the same statement and target.
- [ ] 6.8 Changing data, open transactions and row edits: written as a plan of their own once 3.12 has been in use.

## Phase N · "Belongs here", checked for every phase

- [ ] N.1 Each action is where the editor's users look for it, and appears in its action search under a plain name.
- [ ] N.2 Colours, fonts, icons, spacing and wording follow the editor's published guidelines, in light, dark and high contrast.
- [ ] N.3 Works by keyboard alone and with a screen reader. No shortcut of the editor is taken.
- [ ] N.4 Undo, multi-cursor, split editors and unsaved files behave as with the editor's own features.
- [ ] N.5 With the built-in database tools on, nothing is shown twice; Troth gives way unless the user chose otherwise.
- [ ] N.6 Nothing slows typing: measure completion and colouring in a 5,000-line file before and after, and write the numbers here.
- [ ] N.7 Tried in VS Code, PhpStorm, Android Studio, and Rider for C#, by eye and not by tests alone.

## Order and releases

| Release | Contains | Waits for |
|---|---|---|
| A | Phase 1 | — |
| B | 2.1–2.5, 2.11 | — |
| C | The rest of phase 2 | B in use |
| D | Phase 3, desktop only | — |
| E | Phases 4 and 5 | D in use without lost work |
| F | Phase 6, reading only | E |

A and B are useful alone, so stopping after either leaves nothing half-built. D is the step that is hard to take back: release it as a beta first, with the way back (the older Troth, and the backup of each converted file) tried before it is published.

## Decisions for the user

- [ ] Q1. A personal folder choice beats a shared team rule (1.2).
- [ ] Q2. A paired editor may approve folders by itself (4.6), which today only Troth's window can.
- [ ] Q3. What happens to an open transaction when its window vanishes (3.12).
- [ ] Q4. Which editing features come first (2.12).

# Plan: editor plugins that belong in their editor, on one shared daemon

Status: proposed, not started; revised after one independent review ([findings](daemon-and-native-plugins.findings.md)). It follows [standalone-extensions.md](standalone-extensions.md), whose milestones 1–4 were released with 0.6.0, and replaces its "Optional project · Independent database access".

## What this is for

1. A database is chosen for any file or folder from its right-click menu, as [SQLScope](https://github.com/amffz9/SqlScope) does for the IDE's own database tools.
2. The editing help of a good SQL editor (expand `*`, fix a name, rename an alias) works in SQL files and in SQL inside strings, in every editor.
3. Trees, menus, shortcuts and results look and act like the editor's own.
4. One background program, the daemon, owns connections, passwords, approvals and transactions. The desktop window and the plugins are its clients.
5. **Either one is enough.** Someone with only a plugin can do everything this plan names without ever opening the desktop window, and someone with only the desktop window misses nothing of it. With both, they share connections, approvals and what is held.
6. **Stay where you are.** No task that begins in the editor sends the user to another application. Phases 1 and 2 still do for a new approval; phase 4 ends that.

**Not in this plan:** connections owned by an editor; marketplaces, installers, signing and updating by itself; a plugin that downloads programs; SSH, containers and other remote hosts; running or changing anything through MCP; Azure SQL Database.

## Words

- **Daemon** — Troth running without a window; the only owner of settings, connections and transactions of one user.
- **Client** — the desktop window, or a plugin, connected to the daemon.
- **Language link** — today's editor link: it carries document text and answers with names. It can never approve, connect or run. It may choose among what is already approved (1.7).
- **Control link** — new: it carries what a user does (approve, connect, run). Only paired clients may open it.
- **Root** — an approved workspace folder. **Target** — one connection, one database, and the exact further databases its names may use. A further database is not itself a target.
- **Scope** — which target applies to a file, and why.

## Rules that hold in every phase

- [ ] R1. Nothing read from a repository (source, rule files, workspace settings) can approve, connect, run, or choose a program to start.
- [ ] R2. A plugin never keeps a database password and never opens a database itself. It may ask for one in the editor's own password field and hand it straight to the daemon, which puts it in the system's credential store if the user says so.
- [ ] R3. Typing never runs a statement and never makes Troth connect.
- [ ] R4. An edit is applied only to the document version it was made for, and only after the edited source has been read again and gives the intended SQL.
- [ ] R5. Where something is not known for certain, Troth offers no action or says why. It does not guess.
- [ ] R6. Whatever may have changed something (a statement, a commit, a row edit, a structure change) and has no known outcome is never sent again, and is shown as unknown.
- [ ] R7. With Troth not running, colours, keywords and functions keep working as in 0.6.0.
- [ ] R8. Every feature passes the "belongs here" checks of phase N in VS Code and in a JetBrains IDE before it is released.

## Phase 1 · Choose a database by right-click

Needs no daemon. The menu offers the targets already approved for the root; anything else goes to Troth for approval, as today.

**Scope of a folder**

- [x] 1.1 A root keeps personal choices for its subfolders beside those for single files. A choice covers everything below the folder, by whole path parts (`reports` does not cover `reports-old`); the nearest folder wins.
- [x] 1.2 Order, highest first: personal choice for the file; for the nearest folder; shared exact rule; shared glob; personal choice for the whole root; default of the root. As today, a winner that cannot be used gives no names; nothing lower is tried.
- [x] 1.3 Explain Target names the winning folder and every candidate it beat.
- [x] 1.4 A choice belongs to a path. Settings › Editors lists those whose folder is gone, and says "could not be checked" where the disk or WSL distribution is not there. A choice is never moved or deleted by itself.
- [x] 1.5 The grants file gets a new format version, written only once a folder choice needs it, under the single-owner lock; the old file is kept beside it before the new one replaces it. The demo's own file likewise.
- [ ] 1.6 An older Troth refuses the new file and runs with its editor link off, as it does today with a warning in the log only. The release notes say how to go back, and what is lost by it: every change made since the conversion.

**The menu**

- [x] 1.7 **Troth** in the right-click menu of the project tree, for files and folders. It lists the whole targets approved for the root: its default, its aliases and its earlier choices. It never offers a further database as a target or builds a new combination. Choosing needs no trip to Troth, since it gives no name that was not approved; Settings › Editors shows it at once.
- [x] 1.8 A tick marks an own choice; an inherited one is shown as "from reports". Choosing the ticked one, or **Clear choice**, removes the own choice after showing what then applies. The root's default is changed in Troth.
- [x] 1.9 The same checks as for names apply to the list: none while the rule file waits for review, and none of a database that changed or cannot be confirmed.
- [x] 1.10 Several files and folders of one root change in one step, all or none. A selection over several roots is refused with a sentence.
- [x] 1.11 **Other database…** asks Troth for the selected paths together, as one request, approved or dismissed as a whole. If the root is not approved yet, the request says first that the whole folder will be approved, and with which default.
- [x] 1.12 The menu works on closed files, and says why it is off for a file outside every root or not on disk. The status bar item opens it for the open file.
- [x] 1.13 **SQL dialect only** sets a dialect for a path without a database. It is the plugin's own setting, kept outside the checkout, follows the nearest-folder rule, and is used by the bundled helper too. A database's own dialect always wins.
- [x] 1.14 **Share with team…** needs an alias. It shows the change to `.troth/scope.toml` as a diff, keeps comments and order, and writes only if the file is still the one shown. A path with characters that a glob would read is refused. The change is then reviewed in Troth as any other.

**Done when**

| Given | When | Then |
|---|---|---|
| Root default Billing, Archive approved as an alias | `reports/` is set to Archive | `reports/a/b.sql` gets Archive's columns, `src/x.sql` keeps Billing's |
| The same, and `reports/a/` set to Billing | `reports/a/b.sql` is opened | It gets Billing's: the nearest folder wins |
| Billing approved with Archive as a further database | The menu is opened | Archive is not offered alone |
| Five files selected, two with their own choice | A target is chosen, and writing fails | None has changed |
| A database not approved for the root | It is dismissed in Troth | Nothing changed, and its name was never sent to the editor |
| A repository with a rule file naming that folder | The checkout is opened | No personal choice changes |
| The grants file of 0.6.0 | The new Troth is stopped in the middle of converting it | The next start has every approval |

## Phase 2 · Editing help

Written once in the shared language server. VS Code takes most of it through the standard protocol; the JetBrains plugin needs its own small adapter for each kind of action. The full list to choose from is in [database-tool-features.md](database-tool-features.md).

**First**

- [ ] 2.1 The user picks from that list; the order below follows the answer.
- [x] 2.2 Fix a fault found in the review: VS Code's **Complete Here** applies the picked name without checking that the text is still the same. Check it just before applying, here and for every edit below.
- [ ] 2.3 Plugin, helper and Troth tell each other which actions they know, so that an older one of them never leaves an action that does nothing.
- [ ] 2.4 Try rename, quick fixes and highlights beside the TypeScript, Java and Kotlin support before building on them. Where Troth would displace the language's own, offer a separate Troth command instead.

**Actions**

- [ ] 2.5 An edit may cover several places of one statement, also in several joined strings. All ranges belong to one version of the text; every value put in by code keeps its place and its own expression; the result is read again as a whole. One undo step.
- [x] 2.6 **Expand `*`** and `alias.*`, in the table's order. An unqualified `*` over several tables only without `USING` or `NATURAL`. Not offered where a table's columns are not fully known and current.
- [ ] 2.7 **Change to …** for a name the warning calls unknown: the closest names that exist, at most three.
- [ ] 2.8 INSERT: the column list and matching places, without columns the server fills in; ready-made pieces (snippets).
- [ ] 2.9 Warnings from the text alone: UPDATE or DELETE without WHERE, `= NULL`, INSERT with a different number of columns and values.
- [ ] 2.10 A model of what each name in a statement refers to, through its inner queries. Then, on it: qualify a name, add an alias, rename an alias, highlight its uses. Refused where one use is not certain or the new name would be caught by another.
- [ ] 2.11 Parameter hints for functions and procedures, from held signatures and the built-in lists.
- [ ] 2.12 Search approved names from the editor's own "go to symbol". Only names of approved targets, each with its database.
- [ ] 2.13 JOIN from foreign keys exists already. Look for a concrete gap before writing anything.
- [ ] 2.14 **Format SQL**, last and separate: keeps comments, parameters and values put in by code; refuses a string whose layout it cannot keep.

**Done when** each action has tests in a SQL file, in a joined string, in a string with a value in it, with incomplete structure, and with the text changed while a choice was open; on all four engines where they differ.

## Phase 3 · The daemon

**Built first, on the advice of the review of 333d4bd: the background mode.** The desktop program goes on in the background when its window closes, and an editor starts it without a window once a connection may connect by itself (`decisions.md`, "Without the window"). Since then the window is also a process of its own, started by the program over a private pipe (`decisions.md`), which covers 3.9 and, for that one window, 3.16. It covers, inside one program: 3.13; 3.14 except stopping it from the editor; the confirmed one-time events of 3.7; the quiet second start of 3.12; and 3.17 for the window. What is left is worth doing when a plugin must work with no desktop program installed, or a second client can run queries.

Two steps, each released on its own. No plugin changes in either, so a fault shows in one place.

### 3A · One program, with the boundary in place

The desktop window talks to the core through the control link, still inside one program that lives as long as its window.

- [ ] 3.1 **Who may ask what**, written down first and refused by default: the window, a paired plugin, the language link and MCP each have their own list of calls. Editing connections and accepting certificates are for the window and a paired plugin; the window's saved texts and files are the window's only.
- [ ] 3.2 **Owners.** Every query tab, result, transaction and change plan belongs to the client session that made it, one per window, not one per installation. Every call and event is checked for it. Today a tab is found by its id alone.
- [ ] 3.3 A client that lost its link takes its own work back with a secret given to it at the start, which works once.
- [ ] 3.4 **Operations have ids.** After a lost answer the client asks what became of the operation; it never sends it again (R6). The daemon notes ids and outcomes, not SQL.
- [ ] 3.5 **Saved texts** are changed one tab at a time, with a version; a stale change is refused. Forgetting a text and turning saving off apply to every client and win over a later save. Today each save replaces the whole list.
- [ ] 3.6 Deleting, disconnecting or changing the address of a connection first names the unfinished work of every client on it, and asks.
- [ ] 3.7 Events carry which run of the program they come from. What happens once (open this preview, come forward, may I close) goes to one chosen window and is confirmed by it.
- [ ] 3.8 Answers are limited in size and number per client; a slow one holds up nobody else.
- [ ] 3.9 What belongs to a window stays in it: file dialogs, theme, the question before closing.

### 3B · The daemon by itself

- [ ] 3.10 The daemon is a program without a window. The desktop program has it inside; each plugin brings its own copy, so a plugin alone is enough. Whichever starts first serves everyone, from the same settings. A first rough build of the parts it needs was 10 MB on Windows, 4 MB compressed; the finished one will be larger. Measure it for all platforms before settling on this.
- [ ] 3.11 It holds the same single place per user as today's program and still answers its one message, "come forward", by opening the window if the desktop program is installed. A separate handshake, which brings nothing forward, tells ready, starting, ending and the version. Nothing opens the settings before it holds the place.
- [ ] 3.12 A client starts only its own copy or the installed desktop program, never one named by a checkout's settings, the working folder or a demo run. Two clients starting at once end with one daemon.
- [x] 3.13 It ends after a short grace time when no session is connected and nothing runs, waits or is being settled. A plugin's repeated try to connect is not a session and does not start it again after the user stopped it.
- [ ] 3.14 The user can see that it runs and what keeps it running, and stop it, from the window and from each editor.
- [ ] 3.15 **A client vanishes.** An idle open transaction stays for two minutes, then is rolled back. A running statement is left to its end or time limit first. A commit under way is never followed by a rollback. The next start says what happened, "not known" included. [ASSUMED: two minutes. Longer keeps locks on the server; shorter loses work to a restart.]
- [ ] 3.16 **The daemon dies.** Clients say so and reconnect. Whatever was under way is shown as not known.
- [ ] 3.17 **Closing**, per client: texts not yet saved, running statements, open transactions, row edits, and a window that no longer answers.
- [ ] 3.18 **Versions.** A newer client replaces an idle older daemon, and otherwise says what must be finished first. Nothing is stopped without the user.
- [ ] 3.19 Logging off, shutdown and sleep are separate cases, each tried.
- [ ] 3.20 MCP and the language link move with their rules unchanged. An ended MCP session does not come back.
- [ ] 3.21 Going back to the older Troth is tried after a few days' use, and the release notes say what it loses.

**Done when** the full window test suite passes against a daemon in another process; killing either side at each step of a query, a commit, a row edit and a structure change leaves the state above; and a cold start to the first window is at most 300 ms slower than before on the same machine. [ASSUMED: 300 ms.]

## Phase 4 · Everything set up from the editor

- [ ] 4.1 A plugin uses the list of calls from 3.1. The language link refuses every control call, tested for each one.
- [ ] 4.2 **Pairing.** Once per installation, the daemon itself shows a small window that names the editor and asks. It needs no desktop program. Each side then proves itself at every connection without sending its secret. The secret is in the editor's own secret storage.
- [ ] 4.3 The editor's name is what the plugin says of itself, and the window words it so.
- [ ] 4.4 Say plainly what pairing does not do: another program running as the same user, or another extension in the same editor, may be able to act as that editor. Pairing stops accidents and repositories, not malware.
- [ ] 4.5 Rights are separate: see the connections, approve folders, connect, read by query. Pairing asks for the first three, and for editing connections, together; reading by query is granted per root and target (phase 6). None allows overriding the warning about a powerful login.
- [ ] 4.6 A control call is sent only from a user's action in the editor's own UI, and refused in an untrusted workspace, checked at that moment.
- [ ] 4.7 With pairing, the menu of phase 1 lists every database the user has, and choosing one approves it after one confirmation in the editor that names the folder and the database.
- [ ] 4.8 **Connections in the editor.** Add, test, change and remove one with the editor's own form and password field. Engine, address, login and database are enough to begin; the rest has its default and stands under "More". A pasted connection string fills in the form.
- [ ] 4.9 **Offer what the project already knows**: `.env`, `docker-compose` and common framework settings may fill in the form, when the user asks for it. Nothing is saved or connected until the user presses Save (R1).
- [ ] 4.10 A certificate that changed, and a database that is not the one seen before, are shown and accepted in the editor with the same facts and words as in the desktop window.
- [ ] 4.11 **First use is one path**: choose a connection or make one, choose databases, and return to the same file with names working. No step names a part of Troth the user has not met.
- [ ] 4.12 **Every "no names here" has one button** for its actual cause: connect, enter the password, choose a database, look at changed rules.
- [ ] 4.13 **Check setup** tries each link from the editor to the database and names the first that fails, with its button. Its report holds no names and no secrets.
- [ ] 4.14 Revoking in Settings › Editors ends open sessions and running work at once, and the plugin forgets what it holds.
- [ ] 4.15 WSL is a release of its own: where the secret is kept, which distribution asks, and refusal when that is not certain. Until then a plugin inside WSL keeps phase 1 and 2.

**Done when** a person with an empty machine, one plugin and a database gets names in a file without opening another application or reading a manual; and a review by someone who did not write it finds no way for a repository, an unpaired process on the link, or an MCP session to approve, connect or run.

## Phase 5 · A native database tree

- [ ] 5.1 VS Code: a tree view of its own. JetBrains: a tool window with the platform's tree.
- [ ] 5.2 First databases, schemas, tables and columns, with Troth's words for what is stale, partial or hidden. Keys, routines and sources follow if the first is used.
- [ ] 5.3 Shows what Troth holds. Reading from the server happens only when the user opens a level or asks for it, never when the editor restores the tree. 500 databases and 10,000 tables open within a second from held names, with the editor's own speed search.
- [ ] 5.4 On a table: open, copy the name, insert the name, insert a SELECT, show DDL, use for this folder. "Open in Troth" only where the desktop program is installed, here and everywhere.
- [ ] 5.5 Follows the open file: its database is marked.
- [ ] 5.6 Connections are added and changed from the tree, with the form of 4.8.

## Phase 6 · Run a query from the editor

Reads only.

- [ ] 6.1 **Proof first.** For each engine and version, write down and test how a run is held to reading, whatever the desktop's settings for that database are. Today's check lets a database that allows changes pass at once, and one that is read-only pass with a warning when the login could write; SQL Server has no read-only session. An engine that cannot ensure it is not offered.
- [ ] 6.2 A run mark beside each complete statement in SQL files and strings, and a shortcut. Never on save, open or typing.
- [ ] 6.3 **What runs is what was shown**: exactly one statement, the version of the text, its values, the connection and the database. If any of it changed, the run is refused and shown anew. Never the whole file or string instead of a statement; today's preview takes the whole string.
- [ ] 6.4 The first run for a root and target asks. A statement that names another database runs only if that one is approved for the root.
- [ ] 6.5 Values put in by code are asked for and sent as parameters. A statement whose table or clause comes from code cannot be run, and Troth says why.
- [ ] 6.6 Stop, time limit, row limit and paging, as in the desktop window. Connection and database always stand with the results.
- [ ] 6.7 Results: try the platform's own table in JetBrains, and a panel with the editor's colours, font and keys in VS Code, on the same large result before choosing. [ASSUMED: two grids are worth it, since one shared web grid would feel foreign in JetBrains.] Cell contents are shown as text, never as markup.
- [ ] 6.8 Copy; export, where the editor asks for the place and writes the file, not the daemon; and **Open in Troth** with the same statement and target.
- [ ] 6.9 Changing data, open transactions and row edits: a plan of their own once 3.15 has been in use.

## Phase N · "Belongs here", checked wherever a phase shows something in an editor

- [ ] N.1 Each action is where the editor's users look for it, and appears in its action search under a plain name.
- [ ] N.2 Colours, fonts, icons, spacing and wording follow the editor's published guidelines, in light, dark and high contrast.
- [ ] N.3 Works by keyboard alone and with a screen reader. No shortcut of the editor is taken.
- [ ] N.4 Undo, multi-cursor, split editors and unsaved files behave as with the editor's own features.
- [ ] N.5 With the built-in database tools on, nothing is shown twice; Troth gives way unless the user chose otherwise.
- [ ] N.6 Typing is not slowed: in a 5,000-line file, 19 of 20 completions and colourings answer within 100 ms, and none is more than a tenth slower than in 0.6.0. [ASSUMED: these limits.]
- [ ] N.7 Tried in VS Code, PhpStorm, Android Studio, and Rider for C#, by eye and not by tests alone. An exception is written down with its reason.
- [ ] N.8 Easy to read: plain words, one main action, and settings only where a default cannot serve most people.
- [ ] N.9 Count the steps and the changes of window of each common task (first names in a file, another database for a folder, a first query) before and after, and write them here.

## Phase S · Settings worth looking at

For every settings screen: the desktop window's, each editor's, and the connection form. "Amazing, fast, readable and impressive" is the aim; these are the checks for it.

- [ ] S.1 **Fast.** A screen is there within 100 ms and never waits for a server; what must be asked for fills in later without moving what is already shown.
- [x] S.2 **Found.** One search box over all settings, by the words a user would type, also reached from the command palette. It marks what it found.
- [ ] S.3 **Readable.** Each setting has a plain name and one sentence on what changes when it is used. The usual choices stand first; the rest under "More". No wall of checkboxes.
- [ ] S.4 **Seen at once.** A change applies when it is made and shows its effect on the screen: a sample for appearance, the resulting database for a folder choice. No Save button, except where half a change would be wrong, as for a connection.
- [ ] S.5 **Safe.** Every change can be undone from where it was made, and what differs from the default is marked and can be put back. Only what removes access or loses something asks first.
- [ ] S.6 **The state, not only the switch.** Editors, assistants and connections show what is connected now, what is wrong, and the button that puts it right.
- [ ] S.7 **Folders and databases as a picture**: a folder's tree with the database that applies to each part and where it comes from, changed in place.
- [ ] S.8 In an editor the screens use that editor's own settings pages and controls where they can do the job, and the same words as the desktop window.
- [ ] S.9 Looked at in light, dark and high contrast, narrow and wide, by keyboard, with 1 and with 200 connections. Each screen is graded before and after against a written list, and is not released with an open fault on it.

It starts with Settings › Editors in release A, since phase 1 changes it anyway.

## Order and releases

| Release | Contains | Waits for |
|---|---|---|
| A | The fault of 2.2, then phase 1 | — |
| B | 3A | — |
| C | 3B | B in use without lost work |
| D | Phase 4, then the same for WSL | C in use without lost work |
| E | Phase 5 | D |
| F | Phase 6 | D, and the proof of 6.1 |

Phase 2 depends on none of these and goes in between, a few actions with each release. The way to D is kept short, since it ends the switching between applications. C is the step that is hard to take back: use it for a while before building on it.

## Decisions for the user

- [ ] Q1. A personal folder choice beats a shared team rule (1.2).
- [ ] Q2. Switching among targets already approved for a root happens in the editor without confirming in Troth (1.7). The review advised confirming each one there. Recommended as written: it gives no new names, and confirming would take away the point of the menu.
- [x] Q3. A paired editor may approve folders and set up connections by itself. Decided: a plugin alone must be enough.
- [ ] Q4. What happens to an open transaction when its window vanishes (3.15).
- [ ] Q5. Which features come first (2.1).

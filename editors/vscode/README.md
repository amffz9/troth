# Troth for VS Code

**Complete table and column names as you write SQL, even inside the strings of PHP, Java, Kotlin, C#, JavaScript, TypeScript, Python and Go.** Troth uses the database you choose for your project or file.

~~~php
$sql = 'SELECT o.OrderDate FROM Orders AS o';
~~~

Replace `o.OrderDate` with `o.` to see columns from `Orders` in your database. Suggestions appear automatically in `.sql` files and inside strings. If another SQL extension supplies suggestions in `.sql` files, turn off `troth.suggestions.sql` and run **Troth: Complete here** to ask Troth alone.

- **Explore your schema.** Hover over a name for details or use **Go to Definition** to inspect a table’s columns and keys.
- **See what the database knows.** In a bound folder, tables and columns that exist are coloured as such, and a table or column the database does not have gets a warning before you run anything.
- **Write a `*` out.** With the cursor at the `*` of `SELECT *` or `o.*`, the lightbulb (Ctrl+.) puts the names of its columns in its place.
- **Work across databases.** Right-click any file or folder and choose which of your databases it uses.
- **Check a query.** Preview the statement at the cursor in Troth Desktop without running it.

- **See SQL as SQL.** Keywords, text, numbers and comments are coloured in `.sql` files and in SQL inside the strings of a program, right after installing: no database, no Troth Desktop.
- **Keywords and functions without a database.** SQL keywords, data types and the built-in functions of SQL Server, PostgreSQL, MySQL or SQLite are suggested by where the cursor stands, also right after installing.

**Names need Troth Desktop.** Desktop manages credentials and approvals. Colours, keywords and functions do not need it. The extension works alongside other SQL extensions and writes nothing to your workspace.

## Install

1. Install the `.vsix`: `code --install-extension troth-vscode.vsix`.
2. Trust the workspace. In Restricted Mode the extension is off and starts nothing. SQL is coloured from here on.
3. For names from your database, get Troth (the desktop app) and start it once, from wherever you keep it. Troth remembers where it runs from, and **Start Troth** in the status item starts it from there afterwards. To have names without ever opening Troth, turn on **Connect by itself** in the connection's settings there: VS Code then starts Troth in the background.

The extension carries `troth-editor`, the small part of Troth it talks through, for Windows, macOS and Linux (x64 and ARM). To talk through another program, set `troth.path` in your **user** settings to a `troth-editor` or to Troth itself. Workspace and folder settings are never read for this: a repository cannot choose the program that runs.

### Remote and WSL windows

The extension is a *workspace* extension (`extensionKind: ["workspace"]`) and must run where the files are, because Troth places folders by their paths.

- **WSL**: open the folder in WSL, then in the Extensions view choose **Install in WSL: <distribution>**. The extension runs inside the distribution, starts an installed Windows `troth.exe` through WSL interop if there is one (it looks in `/mnt/c/.../AppData/Local/Programs/Troth` and `/mnt/c/Program Files/Troth`, then `PATH`; or set `troth.path` to a `/mnt/c/...` path) and adds `WSL_DISTRO_NAME/u` to `WSLENV` so Troth knows the distribution. The working folder is also given as the workspace folder, which tells the proxy the distribution as well. If neither is known, the status says **Connect workspace** and no names are given.
- Do **not** install it as a UI (local) extension for a WSL window: documents then arrive as `vscode-remote:` addresses, which Troth does not accept (only `file:` paths are placed).
- SSH, containers and other remote hosts are not supported; the status item says so.
- Virtual workspaces are not supported.

## SQL in your code

SQL is found in the strings of PHP, Java, Kotlin, C#, JavaScript, TypeScript, Python and Go: every way the language quotes a string, strings joined with its operator or built up with `+=`, and values put into them (`${id}`, `{id}`, `%s`).

A string that reads as a whole statement is recognised by itself. To say that any other string is SQL, mark it: `/* sql */` or `/* language=SQL */` before it, `// language=SQL` (`# language=SQL` in Python) on the line above, `@Language("SQL")` in Java and Kotlin, or an sql template tag in JavaScript.

Troth does not warn about names in text passed to `append` and the like, or in `@Query` and `createQuery`, because it cannot see the whole statement or it may be another query language.

## Connect a folder

1. Open a `.sql` or `.php` file. (In other program files the status item appears once the folder is connected.) The status bar shows `Troth · Not connected`.
2. Click it and choose **Connect Folder…** (or run **Troth: Connect Folder…**). Troth starts if it is not running and comes forward at your request.
3. Troth shows the request in **Settings › Editors**: press the database to choose another one if it is not the right one, tick further databases whose names it may use, and press **Approve**. To change the databases later, press the one beside the folder there. Databases you often use together can be saved as a group and ticked at once. Nothing is approved from the editor.
4. The status bar becomes, for example, `Troth · Local SQL / Billing · Read-only`.

You can also connect a folder from the side bar, with no file open: see below.

## Troth in the side bar

The Troth icon in the activity bar opens a list of the workspace's folders, each with the database it uses and its state, in the words of the status bar. Nothing new is read from a database for it.

- The button beside a folder, and its context menu, hold **Choose Database…**, **Connect Folder…**, **Explain target** and **Disconnect this folder**.
- **Open Troth** at the top brings Troth's window forward at its settings for editors. Nothing in the list needs that window, except to approve a folder.
- While Troth is not running, the view says so and has a **Start Troth** button.

A file, or a folder inside, can have a database of its own; the list shows what applies to the rest.

## Write a * out as column names

Put the cursor at a `*` that stands for columns and press Ctrl+. (or click the lightbulb), then choose **Write * out as column names**. It works in SQL files and in SQL inside the strings of a program. The command **Troth: Write * Out as Column Names** does the same for the `*` at the cursor, or else for the first one in its line.

It is offered only where the result is certain: not for a `*` that multiplies or counts, not across `NATURAL` or `USING` joins, and not when the names of a table are unknown, stale or only partly visible to the login. If the text changed since Troth was asked, nothing is replaced.

## Use several databases in one project

Right-click files or folders in the explorer, or an editor's tab, and choose **Troth: Choose Database…**. With a file open, clicking the status bar opens the same list. The files need not be open, and several can be selected at once.

**Share with Team…** in the list turns your own choice for a file or folder into a rule in `.troth/scope.toml`. It shows the difference first and writes nothing until you press **Add Rule**; you then review the changed rules in Troth.

Where no database is approved, the same list offers **SQL Dialect Only…**: Troth then colours the SQL of those files as SQL Server, PostgreSQL, MySQL or SQLite and suggests that engine's keywords and functions, without a database and without its window open. Until one is chosen, Troth goes by how the text looks. VS Code keeps the choice, not the folder.

- The list holds the databases you have approved for the project folder, also ones on other connections. Picking one takes effect at once; nothing has to be confirmed in Troth.
- A folder's choice covers everything below it, and the nearest one wins. A file's own choice wins over all.
- The title says what applies now and where it comes from. A tick marks a choice made for exactly this file or folder; pick it again, or **Clear Choice**, to go back to what the menu says would apply without it.
- **Other Database…** asks for one that is not approved for the project yet. You choose it in Troth, and from then on it is in the list.

All SQL in one file uses the same connection. Use **Explain target** to see every rule and choice that was considered.

For shared folder rules, use `.troth/scope.toml`. The extension sends the rules to Desktop when the folder opens and whenever they change. Review changes in Desktop before they take effect.

## What the status bar says

| Status | Meaning | What to do |
|---|---|---|
| `Troth · <connection> / <database> [· Read-only] [· Stale / Partial / Not read yet]` | Bound; names come from that database | Nothing |
| `Troth · Troth is not running` | Troth is closed, also in the background | Click, then **Start Troth** |
| `Troth · Not connected` | The folder has no approved target | **Connect Folder…** |
| `Troth · Approve in Troth` | A request is waiting | Approve it in Troth (requests expire after 15 minutes) |
| `Troth · Reading rules` | Troth is waiting for `.troth/scope.toml`; it is sent again | Nothing |
| `Troth · Rule file problem` | `.troth/scope.toml` cannot be read | Click, **Open the rule file**; the tooltip has the reason |
| `Troth · Rules changed: review in Troth` | The rule file changed since approval | Review the change in Troth |
| `Troth · Rule needs a target in Troth` | A rule names an alias that has no target yet | Choose one in Troth |
| `Troth · Unavailable` | The connection is not open, or another database answers to the name | See the tooltip; open Troth |
| `Troth · Connect workspace` | Troth cannot place the folder (path or WSL distribution unknown) | See the tooltip |
| `Troth · No names for this file` | Not a file Troth reads | Nothing |
| `Troth · Restart needed` | Troth started after VS Code asked | **Troth: Restart the language server** |
| `Troth · Not found` | `troth.path` names a program that is not there, or the extension has no `troth-editor` for this system | Correct `troth.path`, or set it to an installed Troth |

Untitled documents get nothing until they are saved as a file.

## Commands

All are in the Command Palette under **Troth**, and in the Quick Pick that opens when you click the status bar item:

- **Explain target** (for the open file, or a folder of the side bar; writes to the *Troth* output channel: every rule that matched and why one won)
- **Connect Folder…** and **Assign Database to This File…** (ask Troth to approve the folder, or to give this one file a database of its own; you choose the database in Troth's Settings, under Editors. A file asked for in a folder that is not approved yet approves the folder too, with the same database)
- **Open object in Troth** (the name at the cursor)
- **Preview statement in Troth** (the selection, or the one statement at the cursor; nothing is run)
- **Disconnect this folder** (ends the folder's approval in Troth at once, with its aliases and file databases; taking access away needs no approval)
- **Complete here** (asks Troth alone and offers its names in a list; use it where another SQL extension owns suggestions)
- **Write * Out as Column Names** (see above)
- **Open Troth** (brings its window forward, and starts it first if it is not running), **Start Troth**, **Restart the language server**

Go to Definition on a table name opens a read-only `troth:` document with its columns and keys.

## Settings

All are user-level (application scope).

| Setting | Default | |
|---|---|---|
| `troth.path` | empty | Full path of the Troth program |
| `troth.suggestions.sql` | `true` | Offer Troth's suggestions automatically in `.sql` files. Turn it off to leave them to another SQL extension; **Complete here** still works |
| `troth.suggestions.php` | `true` | Offer Troth names automatically in SQL strings of PHP files |
| `troth.suggestions.code` | `true` | The same in Java, Kotlin, C#, JavaScript, TypeScript, Python and Go files |
| `troth.colours.code` | `true` | Colour SQL inside the strings of those files, over the colours of the language's own extension |
| `troth.builders` | `[]` | Query builder methods whose argument holds SQL: `{ "method": "where", "argument": 0, "kind": "condition" }`; `kind` is `table`, `columns`, `condition` or `raw`. Nothing is assumed to take SQL unless listed |

## Privacy

No telemetry, no network. Open document text goes to the local Troth program only, over standard input and output, and is held in memory there for the open document. The extension never logs document text.

## Development

```
npm install
npm run build        # esbuild bundle to out/extension.js
npm run lint         # tsc --noEmit
npm test             # unit tests (node's test runner)
npm run test:integration   # builds the Go program, starts `troth --demo`, runs VS Code
npm run package      # package/troth-vscode.vsix
```

The integration test sets `TROTH_VSCODE_DEMO=1` for the extension host, which makes the extension start the proxy with `--demo`. The variable is read only when VS Code runs the extension's tests (`ExtensionMode.Test`); there is no setting for it.

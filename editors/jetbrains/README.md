# Troth for JetBrains IDEs

**Complete table and column names as you write SQL, even inside the strings of PHP, Java, Kotlin, C#, JavaScript, TypeScript, Python and Go.** Troth uses the database you choose for your project or file.

~~~php
$sql = 'SELECT o.OrderDate FROM Orders AS o';
~~~

In PhpStorm, replace `o.OrderDate` with `o.` to see columns from `Orders` in your database. Suggestions work inside single and double quotes, heredoc and nowdoc. You can also use Troth in `.sql` files in IDEs without PHP support.

- **Explore your schema.** Hover over a name for details or use **Go to Declaration** to inspect its definition.
- **See what the database knows.** In a bound folder, a table or column the database does not have gets a warning before you run anything. Where Troth colours SQL, tables and columns that exist are coloured as such.
- **Work across databases.** Right-click any file or folder and choose which of your databases it uses.
- **Check a query.** Preview the statement at the caret in Troth Desktop without running it.

- **See SQL as SQL.** Where the IDE does not colour SQL itself (Database Tools off, or an IDE without it), Troth colours keywords, text, numbers and comments in `.sql` files and in SQL inside the strings of a program, right after installing: no database, no Troth Desktop. **Settings › Tools › Troth › Colours** turns it on everywhere or off.

- **Keywords and functions without a database.** SQL keywords, data types and the built-in functions of SQL Server, PostgreSQL, MySQL or SQLite are suggested by where the caret stands, also right after installing.

**Names need Troth Desktop.** Colours, keywords and functions do not. Database Tools is optional. If you already use its SQL suggestions, choose **Troth: Complete Here** whenever you want suggestions from Troth.

The plugin sends open document text to Troth locally. It never logs that text, writes to your project, connects to a database or changes IDE-wide settings. Desktop manages credentials and approvals.

## Install

1. **Settings › Plugins › ⚙ › Install Plugin from Disk…** and choose `troth-jetbrains-<version>.zip`. SQL is coloured from here on.
2. For names from your database, get Troth (the desktop app) and start it once, from wherever you keep it. Troth remembers where it runs from, and **Tools › Troth › Start Troth** starts it from there afterwards. To have names without ever opening Troth, turn on **Connect by itself** in the connection's settings there: the editor then starts Troth in the background.

The plugin carries `troth-editor`, the small part of Troth it talks through, for Windows, macOS and Linux (x64 and ARM). To talk through another program, set the path in **Settings › Tools › Troth** to a `troth-editor` or to Troth itself. Project files are never read for this: a repository cannot choose the program that runs.

## SQL in your code

SQL is found in the strings of PHP, Java, Kotlin, C#, JavaScript, TypeScript, Python and Go: every way the language quotes a string, strings joined with its operator or built up with `+=`, and values put into them (`${id}`, `{id}`, `%s`).

A string that reads as a whole statement is recognised by itself. To say that any other string is SQL, mark it: `/* sql */` or `/* language=SQL */` before it, `// language=SQL` (`# language=SQL` in Python) on the line above, `@Language("SQL")` in Java and Kotlin, or an sql template tag in JavaScript.

Troth does not warn about names in text passed to `append` and the like, or in `@Query` and `createQuery`, because it cannot see the whole statement or it may be another query language.

## Connect a folder

1. Open a `.sql` or `.php` file. (In other program files the status item appears once the folder is connected.) The status bar shows `Troth · not connected ▾`.
2. Click it and choose **Connect Folder…** (or **Tools › Troth › Connect Folder…**). Troth starts if it is not running and comes forward at your request.
3. Troth shows the request in **Settings › Editors**: press the database to choose another one if it is not the right one, tick further databases whose names it may use, and press **Approve**. To change the databases later, press the one beside the folder there. Databases you often use together can be saved as a group and ticked at once. Nothing is approved from the IDE.
4. The status bar becomes, for example, `Troth · Billing ▾`.

## Use several databases in one project

Right-click files or folders in the Project view, or an editor's tab, and open **Troth Database**. With a file open, clicking the status bar shows the same list. The files need not be open, and several can be selected at once.

- The list holds the databases you have approved for the project folder, also ones on other connections. Choosing one takes effect at once; nothing has to be confirmed in Troth.
- A folder's choice covers everything below it, and the nearest one wins. A file's own choice wins over all.
- The first line says what applies now and where it comes from. A tick marks a choice made for exactly this file or folder; choose it again, or **Clear Choice**, to go back to what would apply without it.
- **Other Database…** asks for one that is not approved for the project yet. You choose it in Troth, and from then on it is in the list.

All SQL in one file uses the same connection. Use **Explain Target** to see every rule and choice that was considered.

For shared folder rules, use `.troth/scope.toml`. The plugin sends the rules to Desktop when the project opens and whenever they change. Review changes in Desktop before they take effect.

## Completion

- **In the strings of a program** Troth's names are offered automatically (setting *In the strings of a program*, on by default). Outside strings Troth is not asked.
- **In `.sql` files** automatic suggestions are Troth's where the IDE has no SQL support of its own (Database Tools off, or an IDE without it). Where it has, they stay the IDE's: turn on *Suggest automatically in .sql files*, or use **Troth: Complete Here**, which asks Troth alone.
- Each name shows its type, and on the right where it comes from (`Billing.dbo.Orders`) and how current it is. A name picked in a double-quoted or heredoc string has `$` escaped.

## Tool window

**Troth** on the right side bar, where the IDE's own Database window is. Also in **View › Tool Windows › Troth** and, by the name *Troth*, in Search Everywhere.

- One row for each folder of the project, with the connection and database it uses, or what is missing in the words of the status bar below. Files open in the folder are named too where they have another database. An older Troth tells only the database of files: the row then shows what the open files have, or says to open one.
- **Enter** or a double-click does what helps next: choose a database, connect the folder (also to bring Troth forward for a waiting approval), explain what is wrong, review changed rules in Troth, restart or reconnect, or open the settings when Troth is not found.
- The buttons are the actions below, for the selected folder: **Troth Database**, **Connect Folder…**, **Explain Target**, **Open in Troth** (at Settings, Editors, where the folder's approval is), **Restart Connection** and **Disconnect Folder**. A right-click has them too, with **Start Troth** and **Reconnect Project**.
- With Troth not running, it says so and has a **Start Troth** link.

Showing the window asks nothing of Troth and starts nothing, also when the IDE opens with it in view.

## Write a * out

Put the caret on the `*` of a `SELECT`, press **Alt+Enter** and choose **Troth: Write \* out as column names**. It works in `.sql` files and in SQL inside strings, for `*` and for `o.*`, in a file that has a database. It is one undo step.

Troth is asked when you choose it. A hint says so when nothing is written: the `*` multiplies or counts, or Troth does not know all the columns as they are now.

## Status bar

| Text | Meaning | What to do |
|---|---|---|
| `Troth · Billing` (`(stale)`, `(not read)`) | Bound; names come from that database | Nothing |
| `Troth · not running` | Troth is closed, also in the background | Click, **Start Troth** |
| `Troth · not connected` | The folder is not approved | **Connect Folder…** |
| `Troth · approve in Troth` | A request is waiting | Approve it in Troth |
| `Troth · reading rules` | Troth waits for `.troth/scope.toml` | Nothing; it is sent again |
| `Troth · rule file problem` | `.troth/scope.toml` cannot be read | See the tooltip |
| `Troth · review rules` | The rule file changed since approval | Review it in Troth |
| `Troth · alias needs a target` | A rule names an alias without a target | Choose one in Troth |
| `Troth · unavailable` | The connection is closed, or the database is ambiguous | See the tooltip |
| `Troth · restart needed` | Troth started after the IDE and could not register | **Restart Connection** |
| `Troth · not installed` | The path in Settings names nothing, or the plugin has no `troth-editor` for this system | Correct the path, or set it to an installed Troth |
| `Troth · disconnected` | You disconnected this project | **Reconnect Project** |

## Actions

In **Tools › Troth**, in Find Action, in the tool window and in the status bar popup (under **More Actions** once names are given):

- **Troth Database**: which approved database the selected files and folders use; also in the right-click menu of the Project view and of editor tabs. **Share with Team…** in it turns your own choice into a rule in `.troth/scope.toml`, after showing the difference. Where there is no database, **SQL Dialect** in it says how to read the SQL for colours, keywords and functions; the IDE keeps that choice, not the project.
- **Explain Target**: which rule chose the database for this file, and why.
- **Connect Folder…**, **Assign Database to This File…**: ask Troth to approve the folder, or to give this file a database of its own.
- **Open in Troth**: the object at the caret, or from the tool window the selected folder.
- **Preview Statement in Troth**: the selection, or the statement at the caret. Nothing is run.
- **Troth: Complete Here**: Troth's names only.
- **Disconnect Folder**: ends the folder's approval in Troth; **Connect Folder…** asks again. With a Troth too old for that, it ends this project's connection instead and **Connect Folder** joins again.
- **Start Troth**, **Restart Connection**.

**Go to Declaration** on a name opens the object's definition from Troth, read-only, with an *Open in Troth* link.

## Settings

**Settings › Tools › Troth** (application level, stored in `troth.xml`, not shared through settings sync):

- Path to `troth` or `troth-editor` (empty: the plugin's own `troth-editor`, then an installed Troth); *Use the demo Troth* for trying it out.
- Suggest automatically in the strings of a program / in `.sql` files; also suggest after a space.
- Query builder methods (`method:argument:kind`, one per line) and whether to offer full three-part names.

## Building

Needs JDK 25 or later, and Go to build `troth-editor` into the plugin (`editors/helper/build.go`). Point `JAVA_HOME` at it in your environment (never in a committed file), then:

```
./gradlew buildPlugin     # build/distributions/troth-jetbrains-<version>.zip
./gradlew test
./gradlew verifyPlugin
```

By default the build downloads PhpStorm (see `platformVersion` in `gradle.properties`) into Gradle's cache. To build against an installed IDE instead, set `TROTH_IDE_PATH` or put `ide.path=<IDE folder>` in `local.properties` (git-ignored).

`RealServerTest` builds `troth` from this repository with `go` and runs the proxy and a headless Troth (`-tags devserver`) with temporary settings folders; it skips when `go` is missing or when a `troth --demo` of yours is already running. `TROTH_E2E=0` skips it.

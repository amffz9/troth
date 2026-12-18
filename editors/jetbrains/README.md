# Troth for JetBrains IDEs

Names from the database a folder is bound to in Troth: completion, hover and Go to Declaration for `.sql` files and for SQL inside ordinary PHP strings (single and double quotes, heredoc, nowdoc). Made for PhpStorm; the base plugin also loads in IDEs without PHP support, for `.sql` files.

The plugin is a thin client. Troth holds the catalog, the approvals and every rule. The plugin never connects to a database, sends nothing over the network, writes nothing into your project, changes no IDE-wide settings and logs no document text. It does not need the Database Tools plugin or any paid feature, and it works beside it.

## Install

1. Install Troth (the desktop app) and start it. The plugin looks for `troth.exe` in `%LOCALAPPDATA%\Programs\Troth` and `%ProgramFiles%\Troth` (macOS: `/Applications/Troth.app`), then on `PATH`. To use another copy, set the path in **Settings › Tools › Troth**. Project files are never read for this: a repository cannot choose the program that runs.
2. **Settings › Plugins › ⚙ › Install Plugin from Disk…** and choose `troth-jetbrains-<version>.zip`.

## Bind a folder

1. Open a `.sql` or `.php` file. The status bar shows `Troth · bind folder ▾`.
2. Click it and choose **Bind Folder…** (or **Tools › Troth › Bind Folder…**).
3. In Troth, approve the request under **Settings › Editors** and choose the connection and database. Nothing is approved from the IDE.
4. The status bar becomes, for example, `Troth · Billing ▾`.

A shared `.troth/scope.toml` can map paths to targets. The plugin sends its content to Troth when the project opens and whenever it changes; changed rules must be reviewed in Troth.

## Completion

- **In PHP strings** Troth's names are offered automatically (setting *Suggest automatically in PHP strings*, on by default). Outside strings Troth is not asked.
- **In `.sql` files** automatic suggestions are off by default, so the IDE's own SQL completion stays as it is. Turn on *Suggest automatically in .sql files*, or use **Troth: Complete Here**, which asks Troth alone.
- Each name shows its type, and on the right where it comes from (`Billing.dbo.Orders`) and how current it is. A name picked in a double-quoted or heredoc string has `$` escaped.

## Status bar

| Text | Meaning | What to do |
|---|---|---|
| `Troth · Billing` (`(stale)`, `(not read)`) | Bound; names come from that database | Nothing |
| `Troth · not running` | The desktop app is closed | Click, **Start Troth** |
| `Troth · bind folder` | The folder is not approved | **Bind Folder…** |
| `Troth · approve in Troth` | A request is waiting | Approve it in Troth |
| `Troth · reading rules` | Troth waits for `.troth/scope.toml` | Nothing; it is sent again |
| `Troth · rule file problem` | `.troth/scope.toml` cannot be read | See the tooltip |
| `Troth · review rules` | The rule file changed since approval | Review it in Troth |
| `Troth · alias needs a target` | A rule names an alias without a target | Choose one in Troth |
| `Troth · unavailable` | The connection is closed, or the database is ambiguous | See the tooltip |
| `Troth · restart needed` | Troth started after the IDE and could not register | **Restart Connection** |
| `Troth · not installed` | `troth` was not found | Install Troth or set its path |
| `Troth · disconnected` | You disconnected this project | **Connect Folder** |

## Actions

In **Tools › Troth**, in Find Action and in the status bar popup:

- **Explain Target**: which rule chose the database for this file, and why.
- **Bind Folder…**, **Bind This File…**: ask Troth to approve the folder, or to give this file a database of its own.
- **Open in Troth**: the object at the caret.
- **Preview Statement in Troth**: the selection, or the statement at the caret. Nothing is run.
- **Troth: Complete Here**: Troth's names only.
- **Disconnect Folder**: ends the folder's approval in Troth; **Bind Folder…** asks again. With a Troth too old for that, it ends this project's connection instead and **Connect Folder** joins again.
- **Start Troth**, **Restart Connection**.

**Go to Declaration** on a name opens the object's definition from Troth, read-only, with an *Open in Troth* link.

## Settings

**Settings › Tools › Troth** (application level, stored in `troth.xml`, not shared through settings sync):

- Path to `troth` (empty: default locations, then `PATH`); *Use the demo Troth* for trying it out.
- Suggest automatically in PHP strings / in `.sql` files; also suggest after a space.
- Query builder methods (`method:argument:kind`, one per line) and whether to offer full three-part names.

## Building

Needs JDK 25 or later. Point `JAVA_HOME` at it in your environment (never in a committed file), then:

```
./gradlew buildPlugin     # build/distributions/troth-jetbrains-<version>.zip
./gradlew test
./gradlew verifyPlugin
```

By default the build downloads PhpStorm (see `platformVersion` in `gradle.properties`) into Gradle's cache. To build against an installed IDE instead, set `TROTH_IDE_PATH` or put `ide.path=<IDE folder>` in `local.properties` (git-ignored).

`RealServerTest` builds `troth` from this repository with `go` and runs the proxy and a headless Troth (`-tags devserver`) with temporary settings folders; it skips when `go` is missing or when a `troth --demo` of yours is already running. `TROTH_E2E=0` skips it.

# Troth Settings and editor extensions

## Hands-on follow-up at `832e895`

I used Computer Use on Windows with the current desktop build in demo mode, a reloaded VS Code development host and a restarted PhpStorm sandbox. The findings below come from interaction with those windows. The test counts farther down apply only to the earlier build.

### 1. Make result filtering independent of scroll history

In billing-dev → Billing, right-click dbo.Orders and choose **Show its first rows**. Open Find, type `Iris`, then choose Filter. Reset the view, select a grid cell, press Ctrl+End, and repeat the filter without rerunning the SQL.

| Step | Matches | Loaded rows | Result limit |
| --- | ---: | ---: | ---: |
| Immediately after opening | 19 | 200 | 500 |
| After jumping to row 500 | 24 | 300 | 500 |

The second view jumped from original row 197 to 444. The UI says “Loaded rows only”, but users have no obvious way to include every row through 500. A copied view can consequently depend on which pages the user visited.

**Recommendation** — Offer “Filter all 500 result rows” and retrieve any missing pages of the existing result without executing the query again. Until then, show “200 of 500 available rows searched” before filtering and keep that scope visible beside Copy view. Verify that jumping to the end and scrolling sequentially give identical matches for the full-result option.

### 2. Identify the SQL behind the grid and each Run action

1. In the same first-rows tab, replace the editor text with `SELECT COUNT(*) AS n FROM dbo.Customers;` and leave the results visible.
2. The tab still reads “Rows of dbo.Orders”. The Orders grid remains visible without an explicit warning that the SQL has changed.
3. Click **Run again for 2,500** in the footer. The demo immediately returns 1,240 Orders rows. Click **Run** above the grid. It returns one row with column `n` and value 1,240. The tab still names Orders.

**Recommendation** — Display “Results from previous SQL” on edit with an action to view the executed statement. Label the footer “Rerun previous SQL for 2,500 rows” and show the statement before rerunning when the editor differs. Refresh the generated tab title after running different SQL. The differing outputs were observed in demo mode. Real database behavior was outside this pass.

### 3. Make “Find dbo.Orders in other databases” lead elsewhere

Right-click dbo.Orders under billing-dev → Billing and choose this command. The search box contains only `Orders`. The first two matches are dbo.Orders and sales.Orders in the current database. Pressing Enter opens the original dbo.Orders again. Constraints and triggers also appear.

Start with exact schema, object name and type matches outside the source database. Offer “Broaden search” for other schemas and related names. Keep the coverage count visible. Here only 12 of 322 databases were searched, with the remaining details compressed into a long footer ending in “and 304 more”.

### 4. Explain offline editor choices

- **VS Code** — With items.sql active, right-click orders.sql → Troth: Choose Database → SQL Dialect Only. The picker title says “SQL Dialect” without naming the target. Selecting SQLite correctly affected orders.sql alone. Include the file or folder in the title so users can check scope before committing.
- **VS Code** — On orders.sql the Troth status correctly reported SQLite chosen for this file. The same menu's **Explain target for orders.sql** returned only “Troth is not running.” Show the local dialect and its source, then explain which database information needs Desktop.
- **PhpStorm** — A folder-level MySQL and MariaDB choice appeared in the status bar of the open items.sql. The submenu also retained its check mark. Both editor overrides were restored to By Folder or Text. The earlier manual helper copy was still in the sandbox, so this run does not prove clean sandbox packaging.

### 5. Smaller desktop issues

- **Stale schema** — Open billing-dev → Billing → dbo.Invoices. The warning says twice that three attempts failed and the earlier read was kept. Combine the explanations and retain the timestamp and Read again action.
- **Closed drafts** — Start a new connection, switch to SQLite, submit without a file and close the tab. Open Orders, follow its Customers relationship, then go Back twice. The closed SQLite form and its required-file error return. Consider skipping explicitly closed drafts in history or identifying the Back target as a saved draft.

### Retested successfully

SQL Server required a login, switching to SQLite removed the login error, and SQLite required a file. Relationship links and Back returned to the correct table. The inspector followed the next row and distinguished NULL from empty text. The Settings Editors link cleared a zero-match filter and revealed the section. The assistant picker exposed separate names for Archive on billing-dev and shop-dev. Escape closed the picker while retaining the Settings filter and leaving sharing off.

No live queries, exports, database approvals or team-rule writes were performed. The missing-path badge and the editor team-rule diff still need visual verification.

---

## Original review at `9895ace`

Windows review of commit `9895ace`. The desktop walkthrough used a production build with a temporary Go overlay that adds `--demo` at startup. The extension tests used scratch data. No live connection was needed.

## Fix first — category links can lead nowhere

1. Open Settings from the command palette.
2. Press Ctrl+F and type `dark mode`. Only Appearance remains, but all five category links still look available.
3. Click Editors. The link takes focus and the page stays on Appearance. The search still says `dark mode`.

When the destination is filtered out, clear the search, reveal the section and move focus to its heading. Keep the filter when its results already include the destination. Add keyboard and mouse regression cases, including a search with zero results.

## JetBrains development sandbox omits the helper

With Desktop closed, start the PhpStorm 2026.3.2 sandbox via `gradlew runIde`. Right-click a SQL file and open Troth Database. The first opening showed “Starting Troth’s editor link”. Reopening reported that the plugin had no troth-editor for this system. SQL Dialect was unavailable.

The built ZIP and the standard sandbox both contained `bin/windows-amd64/troth-editor.exe`. The separate `plugins_runIde/troth-jetbrains` directory contained only the library. Copying the standard sandbox's generated bin directory into this temporary plugin directory restored the menu. Configure the runIde sandbox preparation to include the same helpers and test this with Desktop closed. This finding applies to development launches. The shipping ZIP contained the helper.

## Show the effective dialect while offline

In both VS Code and PhpStorm I selected PostgreSQL for `items.sql`, reopened the picker, verified the check mark and returned to By Folder or Text. Both status bars only indicated that Troth was offline. PhpStorm's separate native action still displayed Generic SQL. Indicate “Troth SQL · PostgreSQL (file)” in the status tooltip and distinguish the plugin's choice from the IDE's own dialect. Show the inherited folder when applicable.

## Smaller improvements

- **Show what reset will do.** After switching to Light, the reset button says “Put back” and its description says “Back to how Troth comes”. Use “Reset theme to Same as the system” so the outcome is clear before clicking.
- **Distinguish duplicate database names.** Searching for `Archive` in the editor request picker correctly groups the two matches under billing-dev and shop-dev. Both buttons expose just “Archive” to Windows accessibility. Include the connection in each accessible name so users navigating by button can distinguish them.
- **Explain the integration test prerequisite.** With the desktop demo open, the VS Code suite stopped at “troth --demo did not stay running (exit 0)”. Closing the demo and rerunning fixed it. On an early clean exit, suggest checking for an existing demo instance.

## Verification

| Surface | Result |
| --- | --- |
| Desktop, Computer Use | Command palette opened Settings. Ctrl+F focused search and selected an existing query. `dark mode` highlighted Dark, Light took effect, and reset restored the system choice. `vscode` found Editors. The request picker filtered by database and Escape dismissed it. |
| VS Code | 48 unit tests and 25 integration checks passed. The extension host exercised SQL and embedded completions, binding, diagnostics, rule review, Share with Team preview and confirmation, and dialect selection and removal. |
| JetBrains | Plugin built. 75 tests passed with zero skips against the local PhpStorm platform, including the real server protocol, path-specific dialects, database choices and protection against writing a rule to a changed file. |
| Shared editor service | Four focused Go tests passed for missing paths, sharing a rule, nearest-folder dialect and database precedence. |

## Remaining manual checks

The walkthrough used isolated editor profiles and a scratch project after the user handled trust prompts. Database binding and team-rule writes were covered by automation. The team-rule preview, a missing-path badge in Desktop and the separate assistant database picker still need visual review. I did not grant database access.

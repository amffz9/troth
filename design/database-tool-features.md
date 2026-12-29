# What database tools offer, and what Troth could take

A list to choose from, not a promise. It was made from the built-in JetBrains database plugin (its actions and inspections), the public pages of the SQL Server and DBCode extensions for VS Code, DBeaver and SQL Prompt, and general knowledge of such tools; the last is not checked product by product. The order of work is in [daemon-and-native-plugins.md](daemon-and-native-plugins.md).

**Today:** "Desktop" — the Troth window has it; "Editor" — the plugins have it; "Part" — some of it; "—" — neither.
**Worth:** 1 — used daily by most people; 2 — often useful; 3 — for some; ✗ — not advised, with the reason.
**Needs:** T — text and held structure only, so it fits the plugins now; D — the daemon and its control link; R — running from the editor.

## Writing SQL

| Feature | Today | Worth | Needs |
|---|---|---|---|
| Complete names, aliases, JOIN from foreign keys | Desktop, Editor | — | |
| Expand `*` or `alias.*` to the column list | Part: offered as a completion | 1 | T |
| Fix a misspelled name | Part: the warning, no fix | 1 | T |
| Qualify or unqualify a name; quote or unquote it | — | 1 | T |
| Add an alias, rename an alias | — | 1 | T |
| Snippets with places to fill (`sel`, `ins`, `upd`), own ones too | — | 1 | T |
| INSERT with its columns filled in | — | 1 | T |
| In a long INSERT, show which column each value belongs to | — | 1 | T |
| Parameter hints for functions and procedures | — | 2 | T |
| Format SQL, with a few style choices | — | 1 | T |
| Highlight every use of an alias, column or CTE | — | 2 | T |
| Fold statements and CTEs, outline of a script | — | 2 | T |
| Select the statement or the subquery at the cursor, growing outwards | Part: the statement | 2 | T |
| Subquery to CTE and back | — | 3 | T |
| Write out GROUP BY from the SELECT list | — | 2 | T |
| Change keyword case | Part: completion follows yours | 3 | T |
| Paste a list from a spreadsheet as `IN (…)` or VALUES | — | 1 | T |
| Turn a query into a string of the program's language, and back | Part: SQL in strings is understood | 2 | T |
| Suggest columns from what is in the table, such as known status values | — | ✗ sends queries while typing | |

## Warnings before running

| Feature | Today | Worth | Needs |
|---|---|---|---|
| Unknown table or column | Editor | — | |
| UPDATE or DELETE without WHERE | — | 1 | T |
| `= NULL` instead of `IS NULL` | — | 1 | T |
| Ambiguous column in a join | — | 1 | T |
| Column missing from GROUP BY | — | 2 | T |
| INSERT whose columns and values do not match in number, or that leaves out a required column | — | 1 | T |
| A join without a condition | — | 2 | T |
| Types that force a conversion and so skip an index | — | 2 | T |
| Alias, CTE or variable that is not used | — | 3 | T |
| Values put into SQL text by code (injection risk), with a change to a parameter | — | 1 | T |
| Check all SQL of a project against the database, also from a build | — | 2 | T |

## Finding things

| Feature | Today | Worth | Needs |
|---|---|---|---|
| Search names across databases | Desktop | — | |
| The same from the editor's own "go to symbol" | — | 1 | T |
| Hover: columns, types, keys | Editor | — | |
| Where a table or column is used in the project's files | — | 1 | T |
| Where it is used in views and procedures of the database | — | 1 | D |
| Search inside procedure and view definitions | — | 1 | D |
| Search for a value in the data of many tables | — | 3 | R |
| Broken views and procedures that name something gone | — | 2 | D |
| Database tree in the editor | Desktop | 1 | D |
| Favourites and recent objects | Part: tabs, back and forward | 2 | D |
| Diagram of a schema, saved as a picture | Part: one table's neighbours | 2 | D |

## Running and results

| Feature | Today | Worth | Needs |
|---|---|---|---|
| Run the statement, the selection, the file | Desktop | 1 in editors | R |
| Ask for parameters | Desktop | 1 in editors | R |
| History of what ran: when, where, how long, how many rows, searchable | Part: texts of closed tabs | 1 | D |
| Saved queries with names | Part | 2 | D |
| Query plan as a readable tree, estimated and actual | — | 1 | R |
| Results: find, filter, sort | Desktop | 1 in editors | R |
| Sum, average and count of the marked cells | — | 1 | R |
| Follow a foreign key from a row, and back to the rows that point to it | Desktop | 1 in editors | R |
| Show one row as a form; long text, JSON, XML and pictures readable | Part: the value alone | 1 | R |
| Pin a result; compare two results | — | 2 | R |
| Copy as CSV, TSV, JSON, INSERT | Desktop | — | |
| Copy as Markdown table, `IN` list, UPDATE; export to Excel | — | 1 | R |
| Charts from a result | — | 3 | R |
| Run on several databases at once and set the results side by side | — | 1 | R |
| Results in the editor below the statement; notebooks | — | 3 | R |
| Run a script file, stopping or going on after an error | Part | 2 | R |
| Warn when a query on a tagged database would change much | Part: read-only, tag, transaction | 2 | R |

## Changing data

| Feature | Today | Worth | Needs |
|---|---|---|---|
| Edit cells, add and delete rows, commit or roll back | Desktop | 2 in editors | R |
| Look at the SQL of an edited row before it is sent | — | 2 | R |
| Import CSV or Excel into a table, with columns matched | — | 1 | D |
| Copy a table or a result to another database | — | 1 | D |
| Compare the data of two tables | — | 2 | D |
| Made-up test data that respects keys | — | 3 | D |

## Structure and code

| Feature | Today | Worth | Needs |
|---|---|---|---|
| Show and copy DDL | Desktop | 1 in editors | D |
| Change tables with a reviewed script | Desktop | — | |
| Script an object as SELECT, INSERT, UPDATE, CREATE, DROP, EXEC | Part | 1 | T |
| Compare the structure of two databases, with a script for the difference | — | 1 | D |
| Save a structure to files, compare later or in version control | — | 2 | D |
| Edit a procedure and save it, with a comparison first | Part: as query text | 2 | D |
| Run a procedure from a form for its parameters | — | 2 | R |
| A class, record or type written from a table or a result | — | 1 | T |
| A migration file from a change, in the project's own tool's form | — | 2 | D |
| Documentation of a schema as Markdown or HTML | — | 3 | D |
| Step through a procedure | — | ✗ different on every engine, and holds locks | |

## Looking after a server

| Feature | Today | Worth | Needs |
|---|---|---|---|
| Who is connected, what runs, who blocks whom | — | 2 | D |
| End a session | — | 3 | D |
| Table sizes and approximate row counts | — | 1 | D |
| Unused and missing indexes | — | 2 | D |
| Users and rights, to read | — | 3 | D |
| Backup and restore | — | ✗ the server's own tools are safer | |

## Connecting

| Feature | Today | Worth | Needs |
|---|---|---|---|
| Passwords kept by the system | Desktop | — | |
| SSH tunnel | — | 1 | D |
| Find connections in `.env`, `docker-compose` or framework settings, and offer them | — | 1 | D; a file only fills in the form, the user saves it |
| Share connections with a team, without passwords | — | 2 | D |
| Start a database in a container | — | 3 | D |
| Colour the editor tab or status by connection | Desktop | 1 in editors | T |
| More engines: Oracle, MongoDB, Redis | — | 3 | each a project of its own |
| AI: write or explain SQL | Part: MCP gives structure to the user's own assistant | ✗ inside Troth; keep MCP | |

## What I would take first

1. **With the plugins as they are:** expand `*`, fix a name, qualify, aliases, snippets, INSERT help, format, and the warnings for a missing WHERE, `= NULL` and mismatched INSERT.
2. **Also without the daemon, and rare elsewhere:** where a table is used in the project; a class or type from a table; paste as `IN (…)`; connection colour in the editor.
3. **Once the daemon is there:** tree, search in definitions, history, compare two structures, SSH tunnel.
4. **Once queries run in the editor:** query plans, several databases at once, sums of marked cells, more copy formats.

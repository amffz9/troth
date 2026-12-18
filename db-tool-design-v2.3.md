# Troth: design v2.3

Date: 2026-12-16. Status: stage 1 is built, and of stage 2 the query editor for SQL Server (§10.2). The rest is not.

## How to read this document

See the [workflow review](design/workflow-review.md) for assumptions to revisit before wider use and the [editor proposal](design/editor-plugins.md) for the JetBrains and VS Code experiments. Proposed changes are separate from current behavior.

- **Sections 1 to 9 specify stage 1**, the structure explorer for SQL Server. They replace everything v2.2 says about stage 1.
- **Section 10 lists the conditions each later stage must meet.** v2.2's text for stages 2 to 5 is draft input for those stages. Where v2.2 conflicts with this document, this document wins.
- Companions: `troth-v2.3-review-and-solutions.md` (detailed reasoning for all 39 findings), `codex-review.md` (the findings X1 to X39), and v2.2 with its ledger and reviews. These earlier documents are not part of this repository.
- Labels: **[V]** read on the page named in §12. **[E]** engineering judgement. **[U]** unverified; the test that settles it is named. **[R]** stated by the user.

### What changed from v2.2

| Area | v2.2 | v2.3 |
|---|---|---|
| Identity | One pin per connection profile | Remembered per database, under a connection (§3) |
| Consistency on SQL Server | `modify_date` before and after the read | The content is read twice and compared; `modify_date` is only a hint (§5.2) |
| Late results | Desired outcome stated, no rule | One publication rule per database (§5.3) |
| Missing objects | Absent from a refresh means dropped | "No longer listed", unless full visibility is proven (§4.2) |
| Foreign keys | Every end must be in the name list, or the read fails | Five end states; an unresolved end never fails the list (§4.3) |
| Object keys | One id per object | Typed keys by catalog class and parent (§4.1) |
| Permissions to act | Spread over several tables that disagree | One decision function in the core (§6) |
| Databases that became another one | Structure readable while unpinned | Nothing is read until the user accepts it (§3.3) |
| Addresses | IP literals only | DNS names allowed for remote servers (§3.1) |
| Environment | Per connection | Per database; unset counts as live (§3.2) |
| Platforms | Windows | Windows required; macOS and Linux kept possible from the start (§8.1) |
| Tests | Some rows only in a superseded document | All stage 1 rows written out here (§9) |

### Decisions in force

From the user [R]:

- Troth is used mainly on Windows with WSL, sometimes on a Mac with Apple silicon, and never on a live server.
- Windows is the platform that must work. macOS and Linux, on x64 and ARM64, are wanted where possible but are not a requirement.
- PHP projects live in WSL on the Windows machine. The databases there are containers reached from Windows through Docker's port mapping, so these are ordinary SQL Server connections.
- The databases are SQL Server 2019 or later.
- "Azure SQL" is a stand-in database on the Mac, used because it is faster there. It is read here as the **Azure SQL Edge container**, not the Azure cloud service [E; to be confirmed].
- No Doctrine or Laravel. A custom builder produces plain SQL.
- No SQL markers in PHP strings.
- "Changing tables" means structure changes.
- Read-only comes first.
- MCP is off by default and not wanted while connected to a live source.

Decided on 2026-12-16. Where they differ from the sections below, they win. Test rows B1 to B4 and U2 below are written for this:

- **The purpose comes first: an object is never filed under the wrong database, and never listed twice.** In the tool that prompted this one, tables of one database appeared under another on the same server. So a check of the server alone is not enough: the database that answered is checked on every read.
- **No approval step** (built, §3.2 and §3.3). By default, every eligible database loads on connection. Profiles can narrow automatic catalog loading to a list of exact names. Discovery and identity checks still cover the server list. Unset counts as live. Automatic refresh defaults to dev and staging and can be changed separately per connection.
- **What is useful at once is loaded at once:** schemas, objects, columns with types, keys, foreign keys, indexes and parameters, read once for the whole database (built, §4.4). Everything else is read when it is opened, twice and compared as in §5.2.
- **Levels differ per engine** (not yet built). SQL Server and PostgreSQL have connection, database, schema, object. In MySQL and MariaDB database and schema are the same thing, and one connection reads them all, so each row's own schema name says where it belongs, never the question that was asked. SQLite has file and object, plus attached files. The adapter declares its levels; the core and the window do not assume them.
- **Each engine gets its own way to a consistent read.** SQL Server does not version its metadata, so a transaction does not help there. PostgreSQL and SQLite (WAL) can use a transaction. MySQL is to be tested.

Recommended by both reviews and adopted as defaults, which the user can change:

- **Live queries with a powerful login** are allowed through a per-session override (§10.2).
- **Changes that need a table rebuild** produce a script for review, with no Run button (§10.3).
- **MCP is off across the whole tool** while any live or unclassified database is open (§10.5).

---

## 1. Stage 1 scope

**Delivers:** connections, the tree, the object view (columns, indexes, keys, constraints, foreign keys in both directions, triggers), source and generated DDL, search over names, the details panel, and Verify.

**Engines:** SQL Server 2019 and 2022, and the Azure SQL Edge container as a dev target, with SQL logins.

**Azure SQL Edge is a best-effort target.** Microsoft retired it on 2025-09-30 and says it no longer supports ARM64 [V], so the Mac depends on an older image that will get no fixes. It also lacks some features along with their catalog views, such as in-memory tables [V]. The adapter therefore checks which catalog views exist before using the optional ones, and lists what it could not read. SQL Server 2022 containers are supported only on x86-64 hosts, and emulation such as Rosetta 2 is untested and unsupported by Microsoft [V], so there is no supported like-for-like replacement on the Mac.

**The Azure cloud service is not in stage 1.** No current use is known. The notes on it in §3 are kept so that the model can take it later.

**Stage 1 sends only its own fixed catalog statements.** It has no editor, runs no user SQL, and has no editor integration, MCP or table changes. That removes the execution risks from this stage entirely.

**The fault it must not reproduce** [R]: tables duplicated, placed under the wrong database and schema, mixed between schemas, with no sign that the connection had failed, possibly against a container that was still starting.

## 2. Rules the core must keep

| # | Rule |
|---|---|
| R1 | A result is accepted only from the database it was requested from. The evidence comes from the same session and batch as the data. |
| R2 | A unit is replaced whole or not at all. Nothing is merged row by row. |
| R3 | A superseded result, **success or failure**, changes nothing. |
| R4 | One node per identity. A duplicate key in a result is an error that names the query. |
| R5 | Unknown is never shown as empty, partial is never shown as complete, and "not visible" is never shown as "deleted". |
| R6 | Nothing the tool cannot prove is labelled as proven. |
| R7 | The server compares names, using its own collation. The client compares keys. |
| R8 | Every refusal and failure is shown where the user is looking, with its reason. |

---

## 3. Connections and databases

### 3.1 Connection profile

A profile is a **route and a credential reference**. It is never evidence of which database answered.

| Field | Rule |
|---|---|
| Id | Internal and stable; never the label or the address |
| Label, colour, glyph | Required; no two profiles share a colour and glyph pair |
| Address | An IP literal for local containers, or a DNS name for remote servers. `localhost` is refused with `127.0.0.1` offered, because another listener on the other address family can answer it. |
| TLS name | The name the certificate is checked against. Defaults to the DNS name. |
| TLS policy | Always encrypted. By default the certificate is remembered on first use, wherever the server is, because servers with a self-signed or expired certificate have to work without more settings [R]. The first connection is therefore not protected against another server in between; verifying is the setting for that. If a remembered certificate no longer matches, the login is not sent; both certificates are shown and the user accepts the new one in one action. Accepting says nothing about the databases, which are compared with what is remembered of them as always. Measured: SQL Server without a certificate of its own makes a new one at every start, so a restarted container asks once. Trusting an unverified certificate is an explicit choice with a permanent badge. The adapter always sets both driver options and never relies on defaults. |
| Login | Reference into the operating system's credential store (§8.1), or asked for each session. Connection strings never appear in logs or errors. |
| Environment | dev, staging, live, or not set. Not set counts as live. It applies to every database of the connection that has none of its own. |
| Automatic catalog loading | All eligible databases by default. With onlyLoadNamed enabled, only exact entries in namedDatabases load automatically. An empty selection means discovery only. This also limits refresh on focus. Explicit reads remain available. |
| Principal | Read from the server on every connect. If it changes, what is held becomes stale and visibility is probed again. |

**Azure cloud service (later).** Use the server's full name, `<server>.database.windows.net`. Microsoft says to always use it in connection strings, and that logins made directly to a private IP address or to the `privatelink` name fail [V]. The peer address is shown as information and is never part of identity, because a gateway sits in between. A changed leaf certificate is not an alarm when the chain and the name verify.

### 3.2 Database registry

The core keeps a registry of databases under each profile. It is refreshed on connect and on an explicit server refresh. If the login cannot list databases, one can be named by hand.

Each entry holds: an internal id, the parent profile, the observed evidence with its strength, the remembered evidence with its revision, and optionally an **environment of its own** (dev, staging or live) in place of the connection's. Staging follows the dev rules everywhere except MCP, which needs dev.

| Platform | Equality evidence, per database | Strength |
|---|---|---|
| SQL Server | `database_guid` when visible, database name, `create_date` | Strong with the GUID; medium without it |
| Azure SQL Edge container | As SQL Server. Whether `database_guid` is available there is untested [U, F11]. | Computed from what is returned |
| Azure SQL Database (later) | TLS-verified server name, server-reported name, database name, `create_date` | Medium |

Facts this rests on:

- `database_guid` is NULL while a database is offline or will not start. Seeing its row needs ownership or a server-level permission, and its page does not list Azure SQL Database [V].
- `create_date` changes when a database is renamed on SQL Server, but not on Azure [V]. A new name with the same GUID is therefore a renamed database, and the entry follows it: what was read under the old name is dropped, and the new name is remembered. If two databases have that GUID, as after attaching a copy of the files, neither is followed.
- `physical_database_name` on Azure changes with the service level or a restore [V], so it is information only.
- A cloned data volume can be indistinguishable from the original [E]. The details panel says so permanently.
- The session id is compared only between the start and end of one read. It is never stored.

**First sight is remembered without a question.** When a server lists a database that nothing is remembered of, its evidence is stored and logged, together with the server's certificate on the first connection. If it cannot be stored, the database is not read, because a later change could not be noticed. SQL Server's own databases (`master`, `model`, `msdb`, `tempdb`) are left out unless the user names them.

**From then on every read is compared with it:**

| GUID | Name | Creation date | Result |
|---|---|---|---|
| Both visible, equal | Equal | Any | The same database |
| Both visible, different | Equal | Any | Another database |
| Hidden now or before | Equal | Equal | The same database, with a note |
| Hidden now or before | Equal | Different | Another database |

A weaker observation never replaces a stronger one: a GUID that was seen stays remembered while it is hidden, and one that becomes visible is added.

### 3.3 A database that became another one

Nothing is read from it, and what was read before is shown only as history, until the user accepts it. One page per connection shows every such database, so that recreating a dev container takes one action instead of one per database.

```
+-- Changed databases on billing-dev   127.0.0.1:1433   CONNECTED   [Read the server list again] --+
| 2 databases on this server have the name of one seen before, but are not the same database.      |
| Billing  [Accept]        Before (since 2026-12-01 09:14)     Now                                 |
|          GUID            6f1d2c3b-...                        51aa9e10-...                        |
|          Created         2026-12-01T09:14:03.120             2026-12-16T13:55:40.311             |
|          Server name     a7f3c2d1e0b9                        c41d9e7702ab                        |
| Archive  [Accept]        ...                                                                     |
| [Accept all 2]                                                                                   |
+--------------------------------------------------------------------------------------------------+
```

- Accepting sends back a token for the evidence that was on screen. If another database answers by then, it is refused. Of several, all are accepted or none.
- What was read from the earlier database is dropped when the new one is accepted.
- Every step is logged with the complete old and new evidence.
- The other databases of the connection stay usable meanwhile.
- A database that is missing from the list is **not listed**, never "deleted". Microsoft documents that an offline database's row is hidden from low-privileged users [V]. It is shown only while something read from it is still held, and stays remembered.

### 3.4 After connecting

Connecting returns as soon as the server has answered. Its databases are then checked (§6.1) and their names loaded in the background, three at a time, or one at a time if any of them counts as live. Until its turn is over a database shows "checking". Each one appears when it is ready, so a slow or locked database holds up no other. A server that was just started lists a database as online a moment before it lets anybody in, so such a database is tried again four times within 20 seconds; after that there is Retry. On live this first load is the only read that nobody asked for.

---

## 4. The catalog model

### 4.1 Object keys

A key is typed, so different things can never collide:

`{ database entry, catalog class, engine id or (namespace, name, signature), parent key, creation stamp }`

| SQL Server class | Key below the database |
|---|---|
| Schema | `schema_id` |
| Table, view, routine, synonym, sequence, constraint, table or view trigger | `object_id` + `create_date` |
| Column | parent + `column_id` |
| Index | parent + `index_id` (the same number repeats under other tables) |
| Database-level trigger | class + `object_id` |

Other engines' keys are fixed when their adapter is written, but the type must already express them: PostgreSQL relations and routines live in different catalogs and routines overload; MySQL and SQLite objects are keyed by name within a class. A writable name alone is never proof that an object is the same one as before.

### 4.2 What the login can see

SQL Server limits metadata to objects the user owns or has some permission on, so a query can return a subset without an error [V]. Each database therefore carries a **coverage** value:

| Coverage | When | Effect |
|---|---|---|
| **Full** | The login is a `sysadmin` member or enters the database as `dbo`. DENY does not apply to `sysadmin` members [V], and `dbo` "has all permissions in the database and can't be limited" [V]. Test C10. | Counts are totals. The page of an open object that is absent from a refresh says "dropped". |
| **Not proven** | Every other login, including `db_owner` members, for whom the pages checked give no such promise | Counts read "96 visible to this login". The page of an open object that is absent says "no longer listed". "Referenced by" says "2 visible". |

- **A new list replaces the old one whole.** An object it does not have leaves the explorer, search and completion at once, and nothing about it is remembered, unless its page is open: only that page says what became of it. Earlier versions kept a row for every removed object, so a table that was dropped and created again was listed twice, old beside new.
- Coverage is probed on connect, on refresh and when the principal changes. "Dropped" requires full coverage for both reads.
- If coverage was full and no longer is, everything held for that database is stale until it is read again: the login may see less now.
- The tool never states how many objects are hidden, because the server does not say.
- A definition the server withholds is shown as **HIDDEN**. Microsoft documents NULL for definitions in modules, defaults, checks and computed columns [V]. It is never turned into an empty string.
- If access to something is lost, its cached detail is no longer displayed.

### 4.3 Foreign keys and index parts

Each end of a foreign key has exactly one state:

| State | Shown as |
|---|---|
| Resolved | `dbo.Customers(Id)` with a link |
| Not accessible | "a table this login cannot see" |
| Outside loaded scope | "in another database, not loaded" |
| Missing | "target does not exist" (possible on SQLite) |
| Unknown | "cannot resolve", with the reason |

**An unresolved end never fails the name list or the table.** On SQL Server the referenced table always exists [E], so an end that is absent from the list means "not accessible" when coverage is not proven. When coverage is full it means the read was inconsistent, and it is read again. How SQL Server reports a foreign key to a hidden table is not stated on the page checked [U, C19].

Index parts are columns, expressions or "not accessible". They are never assumed to be simple columns.

### 4.4 Units

| Unit | Content | Read when |
|---|---|---|
| **Server** | Databases, their evidence and state, the login and its rights | Connect, server refresh |
| **Names, outlines and edges** | For one database: schemas, every visible object's key, schema, name and kind, its outline, and every visible foreign key. Published together. | The database is expanded, or search asks for it |
| **Detail** | For one object: columns, indexes, keys, constraints, triggers | The object is opened |
| **Source** | Definition text, or DDL generated from the detail | Its tab is opened |

**What is useful at once comes in one read.** The names read also brings an outline of every object: its columns with their types, its keys and indexes with their columns, and its parameters. The tree, search and completion work from that. The object list is read twice as in §5.2, and the outlines once, between the two. A change to an object moves its modification time, so the second read of the list shows it. Each outline row names its own object, and a row whose object is not in the list makes the whole read unusable. On SQL Server 2019, 5,000 tables with 100,000 columns take about 0.55 s.

Nothing else is loaded. Units live in memory only. Opening an object always reads it live. At most 500 detail and source units are held. The least recently used units are dropped from memory first, and a displayed unit never is. Object kinds the adapter does not read are listed by name and count under the database. Within an object, a feature the adapter finds but cannot show, such as a temporal period column, is named in a "not shown in this version" line, and generated DDL for that object is marked incomplete.

---

## 5. Reading and publishing

### 5.1 One read

Each read runs on a catalog session that belongs to one profile and one database, with a lock timeout set on every checkout and a deadline on every call. The lock timeout must be set because SQL Server's default is to wait forever [V]. Whether it covers waits on catalog reads is not stated there [U, C7b], which is why the deadline exists as well.

One batch contains: **stamp, content, content again.** The stamp carries the database evidence, principal and session id, and must match what is remembered of the database. One stamp, at the start, is enough: a session works in the database it logged in to, no statement of the tool moves it, and SQL Server does not let a database be renamed, dropped, detached or taken offline while a session is in it, unless it ends that session (tried on 2019 and 2022). So the stamp guards against one thing, a mistake in the tool itself, such as asking one database's session for another database. Earlier versions read a second stamp at the end, which could not have shown more. Detail also returns the object's **actual** schema, name and key as read from the server. The expected values are never copied into the result as if they were evidence.

Nothing inside a read is retried. A reset or timeout discards everything.

### 5.2 What a SQL Server read proves

SQL Server does not version metadata [V], so there is no snapshot to read from. `modify_date` is documented as moving on `ALTER` and on index changes to a table or view [V]. Nothing there says it moves for every change, so an equal `modify_date` is never used to accept a read or as proof that nothing changed. A different one in a later name list does prove a change, and marks what is held as stale. So do other columns or parameters in the list than in an open object.

Instead, every content section is read twice in the same batch, in the same order, and the two passes are compared field by field in the core. If all sections match, then barring a change that was also reversed in between, there was a moment at which all of them were true together [E].

- **They match:** accepted, shown as "read at".
- **They differ:** the whole read is discarded and started again, up to three times, visibly, with "catalog changing, retrying". After that the unit is failed and the previous one stays, marked stale.
- **What remains possible:** a change made and undone between the passes. The details panel states this. The tool therefore never shows ✓ for a SQL Server read.

Comparison is of typed values. Null, hidden and missing are three different values. Every field that is displayed or used to generate DDL is compared.

Checks on every accepted read: each child's parent is present, no key repeats, no two objects of one class in one schema share a name, every index part is one of the kinds in §4.3, and a table has at least one column. Zero columns on SQL Server is a failed read, never an empty table. Other engines declare their own legal exceptions, such as PostgreSQL's zero-column tables.

### 5.3 Publishing: one gate per database

Each request records, before any I/O: the connection session number, the revision of what is remembered, the principal, the name-list revision, the unit key with its expected schema and name, and a sequence number for that unit.

When it finishes, under one lock:

1. **Discard** if the session number, that revision or the principal has changed, or if the unit was cancelled, dropped from memory or is no longer wanted.
2. **Discard** if a later request for the same unit has already finished, whether it succeeded or failed.
3. **For detail and source:** the returned key, schema and name must equal the entry in the **current** name list. If not, attach nothing, show "moved or renamed since the names were read", and re-read the names. On a live database, offer that re-read as a button instead.
4. **Publish** the whole unit. Names and edges are published together and advance the name-list revision when either differs.
5. After a new name list, keep a loaded detail only if its key, schema and name are unchanged. Otherwise drop it, or if it is on screen, mark it stale with the reason.

Discarded results have no effect of any kind: they do not clear a warning, set an error or change a connection's state. Equivalent requests share one read, which is cancelled only when nobody is waiting for it.

The window asks for the connection list and for each name list separately, so their answers can be of different ages. Each carries the database's **generation**, a number that advances whenever everything held for that database is thrown away. The window never shows a list under a database entry of another generation.

### 5.4 Refresh

| | dev or staging | live or unset |
|---|---|---|
| Names and edges | On demand, and when the window regains focus after a configurable age | On demand only |
| Displayed object | Re-read together with the names | On demand only |
| Objects loaded but not displayed | After a refresh the user asked for, all are read again in the background. After an automatic one, only those missing, stale or with another `modify_date`; the rest keep their "read at" time | All are read again, on demand only |

A refresh never treats an equal `modify_date` as proof that nothing changed. Reconnecting never clears a stale mark; only a new read does.

---

## 6. State, and who may do what

### 6.1 Facts tracked separately

| Fact | Scope | Values |
|---|---|---|
| Transport | Connection | disconnected, connecting, port answers but no engine, certificate refused, login refused, connected, unreachable |
| Availability | Database | online, not ready (with the engine's state word), catalog blocked, unknown |
| Identity | Database | unknown, matching, changed, not listed |
| Coverage | Database | full, not proven |
| Unit | Unit | not loaded, loading, read, stale, failed, no longer listed, dropped |

**Readiness needs positive evidence.** A database is online only when its state is `ONLINE` **and** a session opened in that database has returned its own identity evidence. A successful login is not enough, and neither is a listed database.

**Blocked** means a catalog read hit its lock timeout. The text is "timed out waiting for a lock". A blocking session is named only when the server reports one.

**Login refused** is shown without guessing why, since the server may not say.

### 6.2 One decision function

The core answers `may(action, target)` with allow or refuse plus a reason. The interface asks it and holds no rules of its own. The first matching row wins:

| # | Condition | Show structure | Read or refresh | Search |
|---|---|---|---|---|
| 1 | Another database, or not listed | Earlier data only in a labelled history view | Refuse until accepted, or listed again | Excluded, and said so |
| 2 | Nothing remembered of it | Only the reason | Refuse | Excluded, and said so |
| 3 | Not connected | Held units, marked stale | Refuse; offer Connect | Held names, marked stale |
| 4 | Not ready | Held units, marked stale | Retry only, with the engine's message | Held names, marked stale |
| 5 | Catalog blocked | Held units, marked stale | Retry allowed | Held names, marked stale |
| 6 | Connected, matching, online | Yes | Yes | Yes, with coverage |

A blocked catalog combined with a changed identity is row 1: **identity always wins**. Later stages add columns for complete, run, change and MCP. They do not add a second table.

### 6.3 Status marks

| Mark | Meaning | Treatment |
|---|---|---|
| ✓ Consistent | The engine gave a real snapshot (other engines, later) | Quiet |
| ◷ Read 14:02 | Read successfully; the engine's limits are in the details panel | Quiet. The normal state on SQL Server. |
| ⚠ Stale | Earlier data; the reason is shown | Prominent |
| ⚠ Partial | Something is known to be missing: a unit loading or failed, a hidden definition, or an inaccessible foreign key end | Prominent |
| ✕ Inconsistent | Reads disagreed, or Verify found a difference | Prominent |

Unproven coverage alone is **not** a warning. It changes the wording to "visible to this login", so restricted logins do not show a permanent alarm. Every mark has a word as well as a glyph, and colour is never the only signal.

---

## 7. Screens

Behaviour common to all: no modal dialogs; the connection, database, environment and state are always on screen as text; every action is in the command palette and reachable by keyboard; database text is rendered as text only, with control and direction-changing characters shown escaped.

**Main window and tree**

```
+-- Explorer ------------------------------------------------------------------------------------+
| filter [__________]                                                              [+] [Refresh] |
| v [bB] billing-dev   CONNECTED   127.0.0.1:1433   sa                                           |
|   v Billing        DEV    read 14:02    412 tables, 38 views, 96 routines                      |
|     v dbo                                                                                      |
|         Orders         table    read 14:02                                                     |
|         OrderLines     table    not loaded                                                     |
|         Invoices       table    ! STALE  catalog changing, 3 attempts failed      [Retry]      |
|     > sales                                                                                    |
|       not read in this version: 2 user-defined types                                           |
|   > Archive        DEV    NOT READY  RECOVERING                                   [Retry]      |
|   > Shop                  DIFFERENT DATABASE                                      [Review]     |
| v [rL] live-main     CONNECTED   db.example.com:1433        app_reader                         |
|   v Reporting      LIVE   read 13:58    96 tables visible to this login                        |
| > [gM] old-dev       UNREACHABLE since 13:40   connection refused 127.0.0.1:1434    [Retry]    |
+------------------------------------------------------------------------------------------------+
```

**Object view.** One page, with no clicks needed to see columns, indexes and both directions of foreign keys.

```
+-- [bB] billing-dev > Billing > dbo.Orders   DEV   table   read 14:02:25   [details] [refresh] -+
| ! PARTIAL: 1 default hidden, 1 foreign key target not accessible                               |
| Structure | Source/DDL                                                                         |
| COLUMNS (7)                                                                                    |
|  1 Id          bigint         not null  identity(1,1)              PK                          |
|  2 Number      nvarchar(20)   not null                             UQ_Orders_Number            |
|  3 CustomerId  int            not null                             FK -> dbo.Customers(Id)     |
|  4 CreatedAt   datetime2(3)   not null  default (sysutcdatetime())                             |
|  5 ClosedAt    datetime2(3)   null                                                             |
|  6 Total       decimal(12,2)  not null  default HIDDEN (no permission)                         |
|  7 RegionId    int            null                                 FK -> a table this login    |
|                                                                        cannot see              |
| INDEXES (4)                                                                                    |
|  PK_Orders           clustered, unique       (Id)                                              |
|  UQ_Orders_Number    nonclustered, unique    (Number)                                          |
|  IX_Orders_Customer  nonclustered            (CustomerId, CreatedAt DESC) INCLUDE (Total)      |
|  IX_Orders_Open      nonclustered, filtered  (CreatedAt) WHERE ([ClosedAt] IS NULL)            |
| CHECKS (1)           CK_Orders_Total  ([Total]>=(0))                                           |
| REFERENCED BY        2 visible: dbo.OrderLines(OrderId), sales.Refunds(OrderId)   read 14:02   |
| TRIGGERS (1)         trg_Orders_Audit  AFTER INSERT, UPDATE  enabled  [source]                 |
+------------------------------------------------------------------------------------------------+
```

This example shows a restricted login, to illustrate the partial states. DDL generated from such a unit is labelled incomplete.

**Search.** Every result names its connection and database. The list always ends with what was and was not searched, for example: "searched names in 2 of 5 databases; not searched: Shop (a different database), Archive (not ready), Stock (names not loaded)". "No results" never appears without that line.

**Details panel**, for any node: address and peer, login and principal, database evidence and its strength, since when it is remembered, TLS state, when the unit was read, the consistency method and **its stated limits**, coverage, and the exact catalog statement with a copy button.

**Verify**, on a new session, reports agreement or discrepancies and never "correct":

| Check | Compares |
|---|---|
| V1 | The name list against `INFORMATION_SCHEMA`, for the kinds both cover |
| V2 | Repeated names within a schema and class |
| V3 | Each name resolved by the server returns the listed key |
| V4 | Columns of every listed table and view, and of every loaded detail, against the second source |
| V5 | Each loaded unit against a fresh read |
| V6 | The database evidence against what is remembered |

A V6 difference also counts outside this view: everything held for the database is stale at once, and the server list is read again, so the database becomes "identity changed" if the program's own connection finds the same.

---

## 8. Structure of the program

- **One Go process per user** owns connections, what is remembered of databases, units and state. Wails v3 hosts the window through in-process bindings, with no TCP listener [U, X1 in §9]. The interface stores no structure of its own, so reloading it loses nothing.
- **Modules:** the core has no SQL. Adapters have no interface or caching logic. A dialect package does quoting and DDL generation without I/O.
- **Stage 1 does not build the editor pipe or proxy.** They arrive with stage 4.
- **Storage:** profiles, databases and the log of what was remembered and accepted in the config folder; logs separately; both in the platform's standard places (§8.1) and readable by the current user only. Logs record codes and ids, never server message text.

Catalog side of the adapter. The user-session side is designed with stage 2.

```go
type Adapter interface {
    Open(ctx context.Context, p Profile) (Conn, error)
}

type Conn interface {
    Server(ctx context.Context) (ServerInfo, []DatabaseEvidence, error)
    Names(ctx context.Context, db DatabaseRef) (NamesAndEdges, ReadEvidence, error)
    Detail(ctx context.Context, db DatabaseRef, key ObjectKey) (ObjectDetail, ReadEvidence, error)
    Source(ctx context.Context, db DatabaseRef, key ObjectKey) (SourceText, ReadEvidence, error)
    Resolve(ctx context.Context, db DatabaseRef, name QualifiedName) (ObjectKey, Resolution, error)
    SecondSource(ctx context.Context, db DatabaseRef) ([]NamedColumn, ReadEvidence, error)
    Close() error
}
```

`ReadEvidence` holds the stamp the server returned, and whether the two passes matched. Only the core compares it with what is remembered and decides whether to publish. `Resolution` is found, not visible or missing, or cannot tell.

**Session reuse** avoids repeated logins. Catalog reads share a pool per database with one connection by default. The pool releases idle sessions after ten minutes and reconnects on demand. Each query tab holds its own session so temporary tables and transactions survive between runs. The initial master login needs no SQL batch. Each catalog read applies session settings separately because combining them with the read caused recompilation in earlier measurements. That batch also detects dead connections before a read begins. Verify uses its own session.

**One session per database, or a few for all?** A shared session can read any database with `EXEC [Name].sys.sp_executesql`, which runs in that database and leaves the session where it was. Measured with 20 databases of 300 tables each, three reads at a time, databases already warm: 0.69 s with new sessions for each against 0.58 s with three shared ones on 2022, 0.49 s against 0.36 s on 2019; every later refresh takes about the same or is faster with its own sessions. The lists were identical, also for a login with access to one table per database. Sharing saves too little to give up sessions that can never be in the wrong database. Its one real advantage is that an idle session keeps others from renaming, dropping or restoring its database, which a shared one does not.

### 8.1 Platforms

| | Windows x64 | macOS ARM64 | Linux x64 and ARM64, Windows ARM64, macOS x64 |
|---|---|---|---|
| Status | **Required.** Stage 1 is judged here. | Wanted next, for the Dev machine | Wanted where possible |
| Credentials | Credential Manager | Keychain | Windows and macOS as left. Linux: Secret Service, for example GNOME Keyring; without it, ask each session and never write a password to a file. |
| Config and logs | `%AppData%`, `%LocalAppData%` | `~/Library/Application Support`, `~/Library/Logs` | Windows and macOS as left. Linux: the XDG config and state folders. |
| Local editor link (stage 4) | Named pipe | Unix socket in a folder only the user can open | The same, per system |
| Shortcuts | Ctrl | Cmd | The system's own |

Rules that keep this cheap:

- **Platform code lives in one small package** behind an interface: credentials, folders, the local editor link, single-instance check and shortcuts. Nothing else may test which system it runs on.
- **The core and adapters use no C code**, so they can be compiled for all six targets from one machine. Every change must compile for all six, which catches drift early. The SQLite driver lists all six [V]. The credential library supports the three systems [V].
- **The window is the uncertain part.** Wails' pages could not be read for this version, so its support per system, its dependencies and whether each build must run on its own system are [U]. Settled by opening an empty window on the Windows machine and the Mac before any screen is written. The interface stays a plain web application, so the shell can be replaced.
- **A platform is called supported only when its rows D1 to D5 in §9 pass on real hardware.** Until then it is "builds, untested". A failure outside Windows never holds up stage 1.
- Profiles and what is remembered belong to one computer and are not synchronised.
- Troth on the Windows machine or the Mac may connect to the live database over the network. Nothing is ever installed on the live server.

---

## 9. Tests for stage 1

Test ids in this section (C, B, P, F, M, X, U, D) are separate from the review's finding ids, which are always written "finding X3" or listed in §10.

**Common setup.** Two SQL Server 2022 containers, A and B, matching the live server's major version, plus a proxy that can refuse, stall, reset or redirect. An independent admin connection applies changes and is the oracle. The test keeps its own model of what should exist. Mid-read tests pause **on the server**: the test build's batch waits for an application lock between sections, and the test holds that lock. Pausing the delivery of results does not count.

The structure, identity and publication rows also run on the oldest dev version in use. Every row records the engine version. A skipped row names the capability it leaves unproven. Inherited rows whose text was only in v2.1, which was not in the review pack (C1 to C6, C9, C11, C12, M1 to M3), are written anew here from their use in the reviews.

### Structure

| # | Do | Expect |
|---|---|---|
| C1 | `dbo.Orders` with different columns in two databases on one server | Each under its own database with its own columns |
| C2 | `dbo.Orders` and `sales.Orders` in one database | Two nodes, each with its own detail |
| C3 | Case-sensitive database with `Orders` and `orders` | Two nodes; V3 passes |
| C4 | Drop and recreate a table with the same name | New key; listed once; old detail gone, or marked "dropped" where it is open |
| C5 | Move `dbo.Orders` to `sales`, then refresh | One node, under `sales` |
| C6 | Rename a table | One node, same key, new name |
| C7a | Change a table between the two passes | Discarded and retried; nothing mixed is shown |
| C7b | Hold an uncommitted `ALTER` on a table, then open it | Either the state before the change, or a visible timeout within the limit. Never a hang, never the uncommitted state. |
| C7c | Change and revert between the passes | May be accepted; shows ◷, never ✓; the details panel states the limit. Measured on 2019 and 2022: undoing a column rename was still detected, because each rename moves `modify_date`. That is not relied on. |
| C7d | Change content between the passes while `modify_date` is equal (stubbed) | The difference is found |
| C7e | Change continuously | Failed after three attempts; the previous unit stays, marked stale |
| C8 | 5,000 tables of 20 columns; 300 databases | Correct; measurements recorded |
| C9 | A table with many indexes, keys, checks and foreign keys | No repeated column or part |
| C10 | Logins: `sysadmin`, database owner, `db_owner` member with an object DENY, rights on a subset | Coverage is full only for the first two. No total is claimed for the others. Hidden definitions say HIDDEN. Measured on 2019 and 2022: denying VIEW DEFINITION to a `db_owner` member hid nothing. Coverage for that login still stays "not proven". |
| C11 | Run Verify on every fixture | V1 to V6 agree; a planted adapter error is caught |
| C12 | Random create, rename, move and drop | Names and structure equal the model after every step; keys checked separately |
| C13 | Trigger-only, default-only, index-only and foreign-key-only edits, then refresh | Each appears |
| C14 | A table listed with zero columns returned (stubbed) | Failed read, never an empty table |
| C15 | Repeated index numbers on different tables; a synonym, view and routine with similar names | No collisions |
| C19 | Restricted login; visible table with a foreign key to a hidden one | The list loads. The end says "a table this login cannot see". No "catalog changing". |
| C20 | Restricted login; revoke access to one referencing table, then refresh | It leaves the list; its open page says "no longer listed"; "Referenced by" claims only what is visible; never "dropped" |

### Databases and identity

| # | Do | Expect |
|---|---|---|
| B1 | Connect to three databases, replace one, hide one, add one, then refresh | The unchanged and the new database work. The replaced one waits to be accepted. The hidden one is not listed. Nothing read from one is shown under another. |
| B2 | Recreate the container with ten databases | One page and one action; ten separate entries in the log |
| B3 | Reconnect with a login that cannot see the GUID | The same database if its name and creation date match; the GUID stays remembered |
| B4 | Rename a database | Followed to its new name; nothing read under the old name is shown |
| B5 | Start B from a copy of A's volume | Treated as the same; the limit is stated in the details panel |
| B6 | Leave the environment unset | Read-only. No automatic refresh unless explicitly enabled. |

### Publication

| # | Do | Expect |
|---|---|---|
| P1 | Two refreshes; the older finishes last | The older one changes nothing |
| P2 | An old read fails after a newer one succeeds | No error, no stale mark |
| P3 | Pause a detail read, move the table to `sales` without refreshing names, release | Nothing attaches under `dbo`; a retry or "moved or renamed" is shown |
| P4 | Pause a read, reconnect, release | Discarded |
| P5 | Pause a read, change the environment or the principal, release | Discarded |
| P6 | Close the object during its read | Discarded; memory is released |
| P7 | Change only a foreign key, then refresh | Both directions update together |
| P8 | Cut the connection at many points in a batch | Nothing partial is shown |

### Connection

| # | Do | Expect |
|---|---|---|
| F1 | Refresh repeatedly while the container starts | An independent probe records when the database truly answers. Before that: no database online, no unit published, and **every refresh shows its failure**. "Connecting" alone does not pass. |
| F2 | Accept then close, stall, reset or send garbage; pause the container | "The port answers but no database engine does", within the deadline |
| F3 | Hold one database in `RESTORING` | Not ready, with the engine's word; siblings work |
| F4 | Stop A, restart the tool, start B on the same port | Identity changed for every database |
| F5 | Restart the same container | The new certificate is shown and accepted once; then the databases still match; old units stay stale until re-read |
| F6 | Drop the network | Every call ends within its limit |
| F7 | Wrong password | Login refused, with no invented cause |
| F8 | Two listeners on `127.0.0.1` and `[::1]` | The literal address is the one reached; `localhost` refused |
| F9 | Blocked catalog and changed identity at once | Identity changed, on every screen |
| F10 | Remote DNS name: valid certificate, wrong name, rotated certificate | Verify: accepted, refused, accepted. A self-signed, expired certificate: remembered or trusted; refused by verify |
| F11 | The Azure SQL Edge container: the structure, identity and publication rows | Same results, or each difference listed. The evidence it returns is recorded. **Support is not claimed until this passes.** |

### Several connections, safety and content

| # | Do | Expect |
|---|---|---|
| M1 | Two connections with identical names, different columns | Never mixed |
| M2 | One connection fails | The other is unaffected |
| M3 | Swap the containers behind two connections, with a tool restart | Both report changed identity |
| M4 | Refresh A and B together under the race detector | No race; no unit under the wrong connection |
| X1 | Look for listening TCP sockets | None |
| X2 | Names and definitions holding HTML, markdown, control and direction-changing characters | Shown as text, with controls visible |
| X3 | Plant known secrets in the password, server errors and definitions | Absent from logs and config |
| X4 | Record all statements sent | Only the fixed catalog statements |
| U1 | One assertion per row of §6.2 and mark of §6.3, on every screen | Text and behaviour match |
| U2 | Keyboard only: connect, find a table, open it, follow a foreign key | Completes |

### Platforms

Run on Windows x64 for stage 1, and on any other platform before it is called supported.

| # | Do | Expect |
|---|---|---|
| D1 | Start, connect, open a table, restart | Works; profiles and what is remembered are still there |
| D2 | Save a password, restart, reconnect; then repeat with no credential store available | Stored in the system's store; without one, asked for each session and never written to a file |
| D3 | Inspect the config and log folders as another user | Not readable |
| D4 | Start a second copy | The first window comes forward; there is still one owner |
| D5 | Rows X1, X2, U1 and U2 | Same results as on Windows |

### Measurements

Baselines are recorded on a named machine; none is promised here. Measured: start to first paint, connect to database list, expand to names shown, open to structure shown, search over 100,000 names, memory, and long tasks in the window.

Work is counted from the server's log, as round trips, statements and rows separately:

| Action | Allowed |
|---|---|
| Connect | Server unit only |
| Expand a database | One names-and-edges batch, then its objects in batches of up to 200 |
| Open an object | One detail batch, independent of database size |
| Idle | Nothing |
| Anything automatic on a live database | Nothing |

The cost of reading everything twice is recorded on its own. If it hurts on a large database, the second pass for names may become a server-side digest, provided C7a to C7e still pass.

### Stage 1 is done when

1. On Windows x64, every row above passes or is listed as skipped with the unproven capability named. Azure SQL Edge may ship later than SQL Server.
2. On the user's own databases, the tree and object views match an independent query of the catalog.
3. Stopping, swapping and half-starting the user's real containers gives the states in §6.

---

## 10. Conditions for later stages

All 39 findings have a place. Items marked **stage 1** are specified above. The rest are conditions: the feature does not ship until its condition is tested. Details are worked out when the stage starts, from the companion document.

### 10.1 Where each finding lives

| Finding | Place | Condition |
|---|---|---|
| X3, X7, X8, X10, X11, X29 | **Stage 1** | §§3 to 6 |
| X12 | **Stage 1** for foreign keys and index parts; each later adapter declares its own legal exceptions | §4.3; PostgreSQL zero-column table and expression index, MySQL foreign key to another database and SQLite broken foreign key all load |
| X30 | **Stage 1** | §9 |
| X28 | Address and certificate rules are **stage 1**; the Azure cloud service is later | §3.1, F10; a real Azure database connects by full name and refreshes after a gateway reconnect |
| X9 | Stage 1 does not depend on change markers. Each later adapter: | A trigger-only and a source-only edit are both detected, or the unit says it is unverified |
| X31 | Work counts are stage 1; completion is stage 2 | Typing on a live database sends nothing. On dev, metadata loads automatically. |
| X34, X35 | Text rendering, logs and storage are stage 1; the rest attach to the feature that needs them | Pipe: another user and a remote client cannot connect, and an editor cannot approve privileged actions. Spool, history and autosave: planted secrets do not survive a crash and restart where disabled. |
| X36, X37, X39 | Fixed here for stage 1; repeated for each stage's text | Each claim says what its source shows; each decision on a [U] names its test |
| X2, X5, X6, X13, X14, X15, X32, X33 | Stage 2 | §10.2 |
| X4, X22, X23, X24, X25, X26, X27 | Stage 3 | §10.3 |
| X16, X17, X18, X19, X20, X21 | Stage 4 | §10.4 |
| X1 | Per-database environment is stage 1; the rest is stages 2 and 5 | §10.2, §10.5 |
| X38 | Public release | The shipped binary's components are listed with licences and source access; network use is documented per feature |

### 10.2 Stage 2: queries, completion, other engines

**Built for SQL Server:** running queries, results, transactions, completion and the kept texts. Its packages are `internal/query` (what may run, and running it), `internal/sqltext` (reading the text) and `internal/complete`. Decided while building it:

- **A session per tab**, opened at the first run. After a run the tab follows the database its session is in.
- **Transactions** [E]: on dev and staging a statement that changes something opens one, and the user commits it or rolls it back. Two other choices per tab: keep each change at once, or open a transaction before every statement. A cancelled statement does not roll back by itself; the tab says what state the transaction is in. A text can end the transaction itself, so it is read first (`unasked.go`): a change that could run after a `COMMIT` or `ROLLBACK` in the same batch is refused, and a `BEGIN TRANSACTION` that may not run does not count. Between batches the server is asked. `NEXT VALUE FOR` cannot be undone; the run says so.
- **`EXECUTE AS`** lasts as long as the session. The run says whom the session acts as, and the next run gets a new session.
- **Rows:** 500 per result unless more are asked for, at most 100,000, and 64 MB per run. A value over 64 KB is cut and marked.
- **On live** only statements known to read are sent. `EXEC` is always refused, since what a procedure does cannot be seen. The rights of the login are read before the first run.
- **The text of every tab is kept on disk**, also of the 50 closed last, unless that is turned off. Results and errors are not kept.
- **Not built:** parameters (X33), following a foreign key from a row, editing a row, exporting a result, and the other engines.

**Running SQL**

- **X2:** the session's server, database, principal and mode are checked before the first statement and after every reacquisition. Test: swap the server after the catalog check; the replacement receives no user SQL.
- **X2, X14, `USE` on dev and staging:** allowed when no target database has become another one (§3.3) and none counts as live. The session's actual database is read after every run, and the tab then belongs to that one. Each result shows the database it ran in. `USE Billing; SELECT…; USE Archive; SELECT…; USE Billing;` must label the results Billing and Archive. The server reports a `USE` in order with the rows, also before an error, but says nothing about one inside `EXEC` [V, live test on 2019 and 2022]. A result of a batch that contains `EXEC` is therefore labelled with the session's database and "EXEC can have read elsewhere". If the tool cannot establish that a target is **permitted**, it refuses.
- **Names of other databases:** SQL Server runs `Archive.dbo.Orders` in the same session and transaction, so no other connection is opened. Completion after `Archive.` offers what is held of Archive on the same connection, marked as Archive's, and never anything of another connection. An engine without such names (PostgreSQL, Azure SQL Database) does not offer them.
- **X1 in queries:** on a dev or staging database, a reference to a live, unset or changed database is refused where it can be seen in the text. Synonyms, dynamic SQL and linked servers can hide one, so only a restricted login prevents it. The tool says so.
- **X5, live queries:** with a reviewed, restricted login the mode reads "Read-only, enforced by the server". With any other login, queries need an override that:
  - is explicit and lasts for one session;
  - ends on disconnect, reconnect or identity change;
  - shows a persistent warning, "Read-only requested, server permits writes";
  - keeps the statement filter active;
  - allows no run started by an editor, no MCP and no managed table changes.
- **X6:** every way of running SQL passes one gate that checks the final text. Test: each entry point against the list of known bypasses, with an independent check that nothing changed.
- **X32:** a cancel ends as confirmed, completed first, or unknown. "More rows exist" requires having read one more. Running again is a new action.
- **X33:** placeholders follow each dialect's grammar, so a PostgreSQL JSON operator is not a parameter. Foreign-key navigation needs a proven source column and the whole key.

**Completion**

- **X13:** with `Customers` still loading, `o.Id` may be offered and a bare `Id` may not.
- **X14:** a rule's schema or search path must match the session, or names are qualified or withheld. A `USE` above a selection that is not being run has no effect.
- **X15:** text the parser cannot place yields keywords only. An unfinished inner query never borrows an outer alias. Forbidden items are tested per dialect.
- **Full names are the normal case** [R]: queries name tables as `Database.dbo.Table`, also several databases in one query, without `USE`.
  - After `FROM` and `JOIN`, the databases of the connection are offered beside schemas and tables. After `Database.` its schemas, after `Database.dbo.` or `Database..` its tables.
  - A name that fits both a schema and a database of the connection offers both, each marked as what it is.
  - A setting inserts tables with their full name. Without it, completion writes full names in a query that already uses them.
  - A column written with a full name is matched on every part that was written. With `Billing.dbo.Customers` and `Audit.dbo.Customers` in one query, `Audit.dbo.Customers.` offers only the columns of Audit's table. If that one is not known, nothing is offered.
  - No foreign key crosses databases, so a join condition between two of them is never presented as one.
- **`AS` in every place it can stand:**

| Text | Completion |
|---|---|
| `FROM dbo.Orders AS o`, `dbo.Orders o`, `AS [my o]` | `o.` offers the columns of Orders, also in the select list above |
| `(SELECT Id AS OrderNo ...) AS x`, `WITH x AS (...)` | `x.` offers `OrderNo` |
| `(...) AS x (A, B)`, `WITH x (A, B) AS (...)` | `x.` offers `A` and `B`, not the inner names |
| `Id AS 'OrderNo'`, `OrderNo = Id` | Same as `Id AS OrderNo` |
| `SELECT Id AS \|`, `FROM dbo.Orders AS \|` | Nothing: a new name is being typed, and Enter must not replace it |
| `CAST(Id AS \|` | Data types |
| `SELECT Id AS OrderNo ... ORDER BY \|` | `OrderNo` as well as the columns; not in `WHERE`, where the server does not know it |
| `UPDATE o SET ... FROM dbo.Orders AS o`, `DELETE o FROM dbo.Orders AS o` | `o` is the table in `FROM` |

### 10.3 Stage 3: table changes

- **X4:** the approved plan is tied to one database, its inputs and its preconditions, and is usable once. The target is checked again **under a lock held through the change**. Each operation's lock is proven by trying a competing change before Run is enabled.
- **X22:** create, add, alter type, drop, primary key and identity each have their own inputs and checks. Every operation on every engine is marked as direct, script only, or unsupported.
- **X23, SQL Server:** explicit transaction, `XACT_ABORT ON`, `TRY/CATCH` with rollback, and separate handling of compile errors and lost connections. Azure SQL Edge is tested on its own.
- **X23, X26, rebuilds:** adding identity to an existing column, and SQLite type or key changes that need a rebuild, produce a script **with no Run button**. It preserves existing values and lists possible data loss and affected dependents.
- **X24, PostgreSQL:** statements that cannot run in the transaction are separate steps. Invalid indexes and sequence positions are checked after failure.
- **X25, MySQL:** a type change restates the full column definition. Each statement commits by itself and is reported as its own step.
- **X27:** outcomes are refused, rolled back, committed, partly committed or unknown. Unknown is never retried automatically. A reverse script is never called undo where data is lost.

### 10.4 Stage 4: editors

The PhpStorm experiment (S1 to S12 in v2.2, plus running, navigation and rule changes from a real project) can be done at any time. It must be finished before stage 4 is designed in detail, and it does not hold up stage 1.

- **X16:** stale and partial states are visible without a click, or uncertain names are withheld.
- **X17:** each file type and command is tested separately on the user's PhpStorm, and unproven paths stay off.
- **X18:** approvals live outside the project. Changed rules need confirmation before a run.
- **X19:** works from a real WSL project on Windows. Projects stored directly on a Mac or Linux machine need no path mapping. Two distributions with the same path stay separate. No mapping means no names.
- **X20:** an edit stays inside one string literal and is re-read afterwards to prove that only the intended SQL changed.
- **X21:** works on real, unmarked examples from the user's builder. Constant pieces are joined first, and dynamic table names give no columns.

### 10.5 Stage 5: MCP

- **X1:** off by default. Opening any live or unset database turns it off across the tool, refuses new calls and discards pending ones. Turning it back on is a deliberate act.
- It reaches only databases individually approved as dev, offers structure only, and has no free SQL in its first version.
- The tool can enforce this for its own connections. It cannot see other programs.

---

## 11. Open points

| # | Question | Assumed |
|---|---|---|
| 1 | Is the "Azure SQL" database the Azure SQL Edge container? | Yes |
| 2 | A few anonymised query strings from the custom builder | Needed for stage 4 only |

Answered on 2026-12-16 [R]: the ports are Docker port mappings, the databases are SQL Server 2019 or later, and Windows is the required platform with macOS and Linux wanted.

Remaining risks: reading twice could be slow on very large databases (measured, with a fallback in §9); a cloned volume cannot be told apart; a change made and reverted during a read can go unseen; the cause of the PhpStorm fault is not known, and this design does not depend on it.

## 12. Sources checked for this version

Read on 2026-12-16 through a fetch tool.

| Claim | Page |
|---|---|
| Visibility of databases, `create_date` and renames, `physical_database_name` | https://learn.microsoft.com/en-us/sql/relational-databases/system-catalog-views/sys-databases-transact-sql |
| `database_guid`: NULL cases, permissions, products | https://learn.microsoft.com/en-us/sql/relational-databases/system-catalog-views/sys-database-recovery-status-transact-sql |
| No versioning of metadata (page read in part) | https://learn.microsoft.com/en-us/sql/relational-databases/sql-server-transaction-locking-and-row-versioning-guide |
| Metadata visibility, NULL definitions | https://learn.microsoft.com/en-us/sql/relational-databases/security/metadata-visibility-configuration |
| Lock timeout default | https://learn.microsoft.com/en-us/sql/t-sql/statements/set-lock-timeout-transact-sql |
| DENY and `sysadmin` | https://learn.microsoft.com/en-us/sql/t-sql/statements/deny-transact-sql |
| `dbo` permissions | https://learn.microsoft.com/en-us/sql/relational-databases/security/authentication-access/principals-database-engine |
| `modify_date` | https://learn.microsoft.com/en-us/sql/relational-databases/system-catalog-views/sys-objects-transact-sql |
| Azure SQL Edge: retirement, ARM64, missing features | https://learn.microsoft.com/en-us/azure/azure-sql-edge/overview and https://learn.microsoft.com/en-us/azure/azure-sql-edge/features |
| SQL Server 2022 containers: x86-64 only, emulation unsupported | https://learn.microsoft.com/en-us/sql/linux/sql-server-linux-setup |
| Credential stores per system | https://github.com/zalando/go-keyring |
| SQLite driver targets | https://pkg.go.dev/modernc.org/sqlite |
| Azure names and private endpoints | https://learn.microsoft.com/en-us/azure/azure-sql/database/private-endpoint-overview |

Not stated on those pages, and therefore measured on SQL Server 2019 and 2022: a foreign key to a hidden table is listed with the hidden table's id but without its column names (C19); denying VIEW DEFINITION on an object removes it from the list for an ordinary login (C10); and the lock timeout does cover catalog reads, failing with error 1222 (C7b). Other claims carried from v2.2 keep the labels they had there.

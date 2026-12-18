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

package mysql

import (
	"fmt"
	"slices"
	"strings"
)

// The login's privileges come from SHOW GRANTS, the only place a login can
// read its own without rights on the mysql database. They decide coverage
// (§4.3) and the words of Rights (query.go).
//
// MySQL lists the privileges of the active roles in the login's own lines;
// MariaDB adds the lines of the current role. Lines that give a role to a
// login, PROXY lines and SET DEFAULT ROLE lines say nothing about objects and
// are skipped. A line this parser does not understand, and any REVOKE line
// (MySQL's partial revokes take global privileges away from some databases),
// makes coverage unproven: it is never guessed. MariaDB writes the password
// hash into its lines ("IDENTIFIED BY PASSWORD '*...'"); the lines are never
// kept, logged or returned, only the privileges read from them.

// grant is one GRANT ... ON ... line.
type grant struct {
	privileges  []string // upper case, as the server names them: SELECT, SHOW VIEW, SHOW_ROUTINE
	database    string   // "*" for every database; otherwise a name, or a pattern when pattern is set
	pattern     bool     // database holds the wildcards % and _ (only on database-level lines)
	object      string   // "*" for every object of the database
	routine     string   // PROCEDURE, FUNCTION or PACKAGE when the grant is on a routine
	grantOption bool
}

// grants is everything SHOW GRANTS said that this adapter understood.
type grants struct {
	lines     []grant
	unknown   int // lines not understood
	revokes   int // REVOKE lines (partial revokes)
	principal string
}

// decodeGrants reads SHOW GRANTS' one column, whatever its name.
func decodeGrants(set resultSet) (grants, error) {
	var out grants
	if len(set.columns) != 1 {
		return grants{}, invalidRead("grants: %d columns, expected 1", len(set.columns))
	}
	for i, row := range set.rows {
		line, ok := row[0].(string)
		if !ok {
			return grants{}, invalidRead("grants: line %d is not text", i+1)
		}
		out.add(line)
	}
	return out, nil
}

func (g *grants) add(line string) {
	upper := strings.ToUpper(line)
	switch {
	case strings.HasPrefix(upper, "REVOKE "):
		g.revokes++
		return
	case strings.HasPrefix(upper, "SET DEFAULT ROLE"):
		return
	case !strings.HasPrefix(upper, "GRANT "):
		g.unknown++
		return
	}
	parsed, kind := parseGrant(line)
	switch kind {
	case grantParsed:
		g.lines = append(g.lines, parsed)
	case grantIgnored:
	default:
		g.unknown++
	}
}

type grantKind int

const (
	grantUnknown grantKind = iota
	grantParsed
	grantIgnored // a role given to the login, or PROXY
)

// parseGrant reads "GRANT <privileges> ON <target> TO <grantee> ...".
func parseGrant(line string) (grant, grantKind) {
	tokens := grantTokens(line[len("GRANT "):])
	on := slices.IndexFunc(tokens, func(t string) bool { return strings.EqualFold(t, "ON") })
	to := slices.IndexFunc(tokens, func(t string) bool { return strings.EqualFold(t, "TO") })
	if to < 0 {
		return grant{}, grantUnknown
	}
	if on < 0 || on > to {
		return grant{}, grantIgnored // GRANT `role` TO `user`
	}
	var g grant
	privileges := strings.Join(tokens[:on], " ")
	for _, privilege := range splitTopLevel(privileges) {
		// Column privileges carry their columns: SELECT (`a`, `b`).
		if open := strings.IndexByte(privilege, '('); open >= 0 {
			privilege = privilege[:open]
		}
		privilege = strings.ToUpper(strings.Join(strings.Fields(privilege), " "))
		if privilege == "" {
			return grant{}, grantUnknown
		}
		if privilege == "PROXY" {
			return grant{}, grantIgnored
		}
		g.privileges = append(g.privileges, privilege)
	}
	target := tokens[on+1 : to]
	if len(target) >= 2 {
		switch strings.ToUpper(target[0]) {
		case "PROCEDURE", "FUNCTION", "PACKAGE":
			g.routine = strings.ToUpper(target[0])
			target = target[1:]
			if g.routine == "PACKAGE" && strings.EqualFold(target[0], "BODY") && len(target) >= 2 {
				target = target[1:]
			}
		case "TABLE":
			target = target[1:]
		}
	}
	if len(target) != 1 {
		return grant{}, grantUnknown
	}
	database, object, ok := splitTarget(target[0])
	if !ok {
		return grant{}, grantUnknown
	}
	g.database, g.object = database.name, object.name
	g.pattern = !database.quotedStar && database.name != "*" && object.name == "*" && hasWildcard(database.name)
	rest := strings.ToUpper(strings.Join(tokens[to+1:], " "))
	g.grantOption = strings.Contains(rest, "WITH GRANT OPTION")
	return g, grantParsed
}

// grantTokens splits a line at spaces outside backticks, quotes and
// parentheses; a quoted part stays whole, quotes included.
func grantTokens(text string) []string {
	var tokens []string
	var current strings.Builder
	depth := 0
	var quote byte
	for i := 0; i < len(text); i++ {
		ch := text[i]
		switch {
		case quote != 0:
			current.WriteByte(ch)
			if ch == quote {
				if i+1 < len(text) && text[i+1] == quote {
					current.WriteByte(ch)
					i++
				} else {
					quote = 0
				}
			} else if ch == '\\' && quote != '`' && i+1 < len(text) {
				current.WriteByte(text[i+1])
				i++
			}
		case ch == '`' || ch == '\'' || ch == '"':
			quote = ch
			current.WriteByte(ch)
		case ch == '(':
			depth++
			current.WriteByte(ch)
		case ch == ')':
			depth--
			current.WriteByte(ch)
		case ch == ' ' && depth == 0:
			if current.Len() > 0 {
				tokens = append(tokens, current.String())
				current.Reset()
			}
		default:
			current.WriteByte(ch)
		}
	}
	if current.Len() > 0 {
		tokens = append(tokens, current.String())
	}
	return tokens
}

// splitTopLevel splits a privilege list at commas outside parentheses and
// backticks.
func splitTopLevel(text string) []string {
	var parts []string
	depth, start := 0, 0
	inQuote := false
	for i := 0; i < len(text); i++ {
		switch ch := text[i]; {
		case ch == '`':
			inQuote = !inQuote
		case inQuote:
		case ch == '(':
			depth++
		case ch == ')':
			depth--
		case ch == ',' && depth == 0:
			parts = append(parts, strings.TrimSpace(text[start:i]))
			start = i + 1
		}
	}
	return append(parts, strings.TrimSpace(text[start:]))
}

// targetName is one side of db.object.
type targetName struct {
	name       string
	quotedStar bool // `*`, a name, not the wildcard
}

// splitTarget reads `db`.`object`, `db`.*, *.* or db.object.
func splitTarget(text string) (targetName, targetName, bool) {
	first, rest, ok := readTargetName(text)
	if !ok || !strings.HasPrefix(rest, ".") {
		// "ON *" means the current database; it never appears in SHOW GRANTS.
		return targetName{}, targetName{}, false
	}
	second, rest, ok := readTargetName(rest[1:])
	if !ok || rest != "" {
		return targetName{}, targetName{}, false
	}
	return first, second, true
}

func readTargetName(text string) (targetName, string, bool) {
	switch {
	case text == "":
		return targetName{}, "", false
	case text[0] == '*':
		return targetName{name: "*"}, text[1:], true
	case text[0] == '`':
		var name strings.Builder
		for i := 1; i < len(text); i++ {
			if text[i] == '`' {
				if i+1 < len(text) && text[i+1] == '`' {
					name.WriteByte('`')
					i++
					continue
				}
				return targetName{name: name.String(), quotedStar: name.String() == "*"}, text[i+1:], true
			}
			name.WriteByte(text[i])
		}
		return targetName{}, "", false
	default:
		end := strings.IndexByte(text, '.')
		if end < 0 {
			end = len(text)
		}
		return targetName{name: text[:end]}, text[end:], true
	}
}

// hasWildcard reports an unescaped % or _ in a database-level grant.
func hasWildcard(name string) bool {
	for i := 0; i < len(name); i++ {
		switch name[i] {
		case '\\':
			i++
		case '%', '_':
			return true
		}
	}
	return false
}

// matchesDatabase reports whether a database-level grant applies to name.
// Database names in grants are compared as the server compares them when
// lower_case_table_names is 0 (case matters); a grant that would match only
// without regard to case does not count, which can only make coverage and
// rights smaller, never larger.
func (g grant) matchesDatabase(name string) bool {
	if g.database == "*" && !g.pattern {
		return true
	}
	if !g.pattern {
		return unescapeWildcards(g.database) == name
	}
	return likeMatch(g.database, name)
}

func unescapeWildcards(pattern string) string {
	var out strings.Builder
	for i := 0; i < len(pattern); i++ {
		if pattern[i] == '\\' && i+1 < len(pattern) {
			i++
		}
		out.WriteByte(pattern[i])
	}
	return out.String()
}

// likeMatch matches SQL LIKE wildcards with backslash escapes.
func likeMatch(pattern, name string) bool {
	if pattern == "" {
		return name == ""
	}
	switch pattern[0] {
	case '%':
		for i := 0; i <= len(name); i++ {
			if likeMatch(pattern[1:], name[i:]) {
				return true
			}
		}
		return false
	case '_':
		return name != "" && likeMatch(pattern[1:], name[1:])
	case '\\':
		if len(pattern) > 1 {
			return name != "" && name[0] == pattern[1] && likeMatch(pattern[2:], name[1:])
		}
	}
	return name != "" && name[0] == pattern[0] && likeMatch(pattern[1:], name[1:])
}

// global returns the privileges granted on *.*.
func (g grants) global() map[string]bool {
	out := map[string]bool{}
	for _, line := range g.lines {
		if line.database == "*" && line.object == "*" && line.routine == "" {
			for _, privilege := range line.privileges {
				out[privilege] = true
			}
		}
	}
	return out
}

// fullCoverage is true when the login provably sees every object of every
// database, with its definition: all privileges, or every privilege that
// information_schema and SHOW CREATE check, granted on *.*, and nothing it
// could not read or that was taken back.
func (g grants) fullCoverage(mariaDB bool) bool {
	if g.unknown > 0 || g.revokes > 0 {
		return false
	}
	global := g.global()
	if global["ALL PRIVILEGES"] || global["ALL"] {
		return true
	}
	needed := []string{"SELECT", "SHOW VIEW", "TRIGGER", "EVENT"}
	if mariaDB {
		// Routine bodies: SELECT on mysql.proc, which global SELECT holds.
	} else {
		needed = append(needed, "SHOW_ROUTINE")
	}
	for _, privilege := range needed {
		if !global[privilege] {
			return false
		}
	}
	return true
}

// canListAll is true when SHOW DATABASES lists every database.
func (g grants) canListAll() bool {
	global := g.global()
	return g.revokes == 0 && (global["ALL PRIVILEGES"] || global["ALL"] || global["SHOW DATABASES"])
}

// isAdministrator is the nearest MySQL has to sysadmin: every privilege on
// every database with the right to grant them, or SUPER.
func (g grants) isAdministrator() bool {
	if g.revokes > 0 {
		return false
	}
	for _, line := range g.lines {
		if line.database != "*" || line.object != "*" || line.routine != "" {
			continue
		}
		for _, privilege := range line.privileges {
			if privilege == "SUPER" || (privilege == "ALL PRIVILEGES" || privilege == "ALL") && line.grantOption {
				return true
			}
		}
	}
	return false
}

// readOnlyPrivileges change nothing.
var readOnlyPrivileges = map[string]bool{
	"USAGE": true, "SELECT": true, "SHOW VIEW": true, "SHOW DATABASES": true, "PROCESS": true,
	"REPLICATION CLIENT": true, "SHOW_ROUTINE": true, "SHOW CREATE ROUTINE": true, "BINLOG MONITOR": true,
	"SLAVE MONITOR": true, "REPLICA MONITOR": true, "SENSITIVE_VARIABLES_OBSERVER": true,
}

// stillAllowedReadOnly are privileges whose statements a read-only
// transaction does not stop (measured: SET GLOBAL, FLUSH and KILL work in a
// session set READ ONLY; table changes and DDL fail with error 1792).
var stillAllowedReadOnly = map[string]bool{
	"SUPER": true, "RELOAD": true, "SHUTDOWN": true, "SYSTEM_VARIABLES_ADMIN": true, "CONNECTION_ADMIN": true,
	"CONNECTION ADMIN": true, "SYSTEM_USER": true, "BINLOG ADMIN": true, "BINLOG_ADMIN": true,
	"REPLICATION SLAVE ADMIN": true, "REPLICATION_SLAVE_ADMIN": true, "SET USER": true, "SET_ANY_DEFINER": true,
}

// rights lists, in words, what the login may change in database: every
// privilege that is not read-only, with where it applies. When readOnly is
// set (the session's transactions are read-only, or the server is), only the
// privileges whose statements that does not stop are listed.
func (g grants) rights(database string, readOnly bool) []string {
	var words []string
	seen := map[string]bool{}
	addWord := func(word string) {
		if !seen[word] {
			seen[word] = true
			words = append(words, word)
		}
	}
	for _, line := range g.lines {
		where := ""
		switch {
		case line.database == "*" && line.object == "*" && line.routine == "":
			where = "on every database"
		case line.object == "*" && line.routine == "" && line.matchesDatabase(database):
			where = "on database " + database
			if line.pattern {
				where = fmt.Sprintf("on database %s (granted on databases like %q)", database, line.database)
			}
		case line.routine == "" && line.database == database:
			where = "on table " + line.object
		case line.routine != "" && line.database == database:
			where = "on " + strings.ToLower(line.routine) + " " + line.object
		default:
			continue
		}
		for _, privilege := range line.privileges {
			if readOnlyPrivileges[privilege] {
				continue
			}
			if readOnly && !stillAllowedReadOnly[privilege] && privilege != "ALL PRIVILEGES" && privilege != "ALL" {
				continue
			}
			if readOnly && (privilege == "ALL PRIVILEGES" || privilege == "ALL") {
				// Only the server-wide ones survive a read-only session.
				if where != "on every database" {
					continue
				}
				addWord("server administration (SET GLOBAL, FLUSH, KILL) " + where + "; changes to data and structure are refused by the read-only session")
				continue
			}
			addWord(privilege + " " + where)
		}
	}
	if words == nil {
		words = []string{}
	}
	return words
}

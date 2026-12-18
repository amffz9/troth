package mysql

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

func unitProfile(port int, policy model.TLSPolicy, pinned string) model.Profile {
	return model.Profile{
		ID: "p-unit", Label: "unit", Engine: model.EngineMySQL, Host: "127.0.0.1", Port: port,
		TLSPolicy: policy, PinnedCert: pinned, User: "unit_login_name",
	}
}

func openUnit(t *testing.T, profile model.Profile, opts Options) (model.Conn, error) {
	t.Helper()
	return openUnitWithin(t, profile, opts, 20*time.Second)
}

func openUnitWithin(t *testing.T, profile model.Profile, opts Options, limit time.Duration) (model.Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if opts.DialTimeout == 0 {
		opts.DialTimeout = 3 * time.Second
	}
	conn, err := New(opts).Open(ctx, profile, "unit-secret-password")
	if conn != nil {
		t.Cleanup(func() { conn.Close() })
	}
	return conn, err
}

func serverLeaf(t *testing.T) *testkit.Leaf {
	t.Helper()
	ca, err := testkit.NewCA()
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := ca.Issue("db.test", []string{"db.test"}, []net.IP{net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

// A pinned certificate that differs stops the login after the TLS handshake:
// the error names the certificate presented, and the login packet, with the
// user name and the password's answer, is never sent.
func TestPinMismatchSendsNoLogin(t *testing.T) {
	leaf := serverLeaf(t)
	server := newFakeServer(t, &tls.Config{Certificates: []tls.Certificate{leaf.TLS}})
	pinned := strings.Repeat("ab", 32)
	_, err := openUnit(t, unitProfile(server.port(), model.TLSPinFirstUse, pinned), Options{})
	var e *model.Error
	if !errors.As(err, &e) || e.Kind != model.ErrTLS || e.PresentedCert != leaf.SHA256 {
		t.Fatalf("got %#v", err)
	}
	if strings.Contains(err.Error(), "unit-secret-password") {
		t.Errorf("the error shows the password")
	}
	time.Sleep(100 * time.Millisecond)
	if loginSent(server.packets(), "unit_login_name") {
		t.Errorf("the login reached a server whose certificate is not the pinned one")
	}
	if len(server.packets()) == 0 {
		t.Errorf("the client did not even ask for TLS")
	}
}

// Under verify a certificate from an unknown authority is refused the same
// way; with the authority given it passes TLS.
func TestVerifyRefusesUnknownAuthority(t *testing.T) {
	leaf := serverLeaf(t)
	server := newFakeServer(t, &tls.Config{Certificates: []tls.Certificate{leaf.TLS}})
	_, err := openUnit(t, unitProfile(server.port(), model.TLSVerify, ""), Options{})
	if kindOf(err) != model.ErrTLS {
		t.Fatalf("got %v", err)
	}
	if loginSent(server.packets(), "unit_login_name") {
		t.Errorf("the login was sent to an unverified server")
	}
}

// A server that does not offer TLS is refused under verify and pin, before
// anything of the login is sent; under trust-unverified the login goes on.
func TestServerWithoutTLS(t *testing.T) {
	for _, policy := range []model.TLSPolicy{model.TLSVerify, model.TLSPinFirstUse} {
		server := newFakeServer(t, nil)
		_, err := openUnit(t, unitProfile(server.port(), policy, ""), Options{})
		if kindOf(err) != model.ErrTLS {
			t.Errorf("%s: got %v", policy, err)
		}
		if loginSent(server.packets(), "unit_login_name") {
			t.Errorf("%s: the login was sent in clear", policy)
		}
	}
	server := newFakeServer(t, nil)
	openUnit(t, unitProfile(server.port(), model.TLSTrustAnyway, ""), Options{})
	if !loginSent(server.packets(), "unit_login_name") {
		t.Errorf("trust-unverified did not log in to a server without TLS")
	}
}

// Nothing listening is unreachable; something that is not MySQL is
// engine-silent.
func TestUnreachableAndSilent(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	if _, err := openUnit(t, unitProfile(closedPort, model.TLSPinFirstUse, ""), Options{}); kindOf(err) != model.ErrUnreachable {
		t.Errorf("closed port: %v", err)
	}
	// Garbage may read as the start of a long packet, so the login waits for
	// the rest until its deadline: a short one keeps the test short.
	for _, mode := range []testkit.Mode{testkit.Garbage, testkit.CloseOnAccept, testkit.Stall} {
		proxy, err := testkit.NewProxy("127.0.0.1:1")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(proxy.Close)
		if err := proxy.SetMode(mode); err != nil {
			t.Fatal(err)
		}
		started := time.Now()
		_, err = openUnitWithin(t, unitProfile(proxy.Port(), model.TLSPinFirstUse, ""), Options{}, 3*time.Second)
		if kindOf(err) != model.ErrEngineSilent || time.Since(started) > 6*time.Second {
			t.Errorf("mode %d: %v after %v", mode, err, time.Since(started))
		}
	}
}

func TestCheckProfile(t *testing.T) {
	good := unitProfile(3306, model.TLSPinFirstUse, "")
	if err := checkProfile(good); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*model.Profile){
		"engine":        func(p *model.Profile) { p.Engine = model.EngineSQLServer },
		"localhost":     func(p *model.Profile) { p.Host = "localhost" },
		"brackets":      func(p *model.Profile) { p.Host = "[::1]" },
		"port":          func(p *model.Profile) { p.Port = 0 },
		"policy":        func(p *model.Profile) { p.TLSPolicy = "" },
		"pin, verify":   func(p *model.Profile) { p.TLSPolicy, p.PinnedCert = model.TLSVerify, "ab" },
		"no user":       func(p *model.Profile) { p.User = "" },
		"host with sep": func(p *model.Profile) { p.Host = "a;b" },
	} {
		profile := good
		change(&profile)
		if checkProfile(profile) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDriverConfigRefusesUnsafeLogins(t *testing.T) {
	c := &conn{profile: unitProfile(3306, model.TLSPinFirstUse, ""), password: "x", opts: Options{}.withDefaults()}
	c.transport = newTransport("127.0.0.1", 3306, "127.0.0.1", tlsPolicy{mode: model.TLSPinFirstUse}, nil, time.Second, testHooks{})
	for _, catalog := range []bool{true, false} {
		config := c.driverConfig("db", catalog)
		if config.AllowCleartextPasswords || config.AllowOldPasswords || config.AllowAllFiles || config.AllowFallbackToPlaintext {
			t.Errorf("catalog %v: %+v", catalog, config)
		}
		if config.MultiStatements != catalog || config.InterpolateParams != catalog {
			t.Errorf("catalog %v: multi %v interpolate %v", catalog, config.MultiStatements, config.InterpolateParams)
		}
	}
}

func cutAll(text string, backslash bool) (texts []string, lines []int) {
	delimiter, from := ";", 0
	for {
		cut, found := nextStatement(text, from, delimiter, backslash)
		if !found {
			return
		}
		if cut.text != "" {
			texts = append(texts, cut.text)
			lines = append(lines, cut.line)
		}
		delimiter, from = cut.delimiter, cut.next
	}
}

func TestNextStatement(t *testing.T) {
	for _, c := range []struct {
		text      string
		backslash bool
		want      []string
		lines     []int
	}{
		{"SELECT 1; SELECT 2", true, []string{"SELECT 1", "SELECT 2"}, []int{1, 1}},
		{"SELECT 'a;b'; SELECT \"c;\"\n;SELECT `d;e`", true, []string{"SELECT 'a;b'", "SELECT \"c;\"", "SELECT `d;e`"}, []int{1, 1, 2}},
		{`SELECT 'it\'s;'; SELECT 2`, true, []string{`SELECT 'it\'s;'`, "SELECT 2"}, []int{1, 1}},
		{`SELECT 'x\'; SELECT 2`, false, []string{`SELECT 'x\'`, "SELECT 2"}, []int{1, 1}},
		{"SELECT 'a''b;'; SELECT 2", true, []string{"SELECT 'a''b;'", "SELECT 2"}, []int{1, 1}},
		{"-- only; a comment\n# another;\n/* and; this */", true, nil, nil},
		{"SELECT 1 -- x;\n+ 1;\nSELECT 2", true, []string{"SELECT 1 -- x;\n+ 1", "SELECT 2"}, []int{1, 3}},
		{"SELECT 1--1;", true, []string{"SELECT 1--1"}, []int{1}},
		{"/*! SELECT */ 1;", true, []string{"/*! SELECT */ 1"}, []int{1}},
		{"\n\nDELIMITER //\nCREATE PROCEDURE p() BEGIN SELECT 1; END //\nDELIMITER ;\nCALL p();", true,
			[]string{"CREATE PROCEDURE p() BEGIN SELECT 1; END ", "CALL p()"}, []int{4, 6}},
		{"SELECT 1;;  ; SELECT 2;", true, []string{"SELECT 1", "SELECT 2"}, []int{1, 1}},
	} {
		got, lines := cutAll(c.text, c.backslash)
		for i := range got {
			got[i] = strings.TrimSpace(got[i])
		}
		want := slices.Clone(c.want)
		for i := range want {
			want[i] = strings.TrimSpace(want[i])
		}
		if !slices.Equal(got, want) || !slices.Equal(lines, c.lines) {
			t.Errorf("%q:\n got %q %v\nwant %q %v", c.text, got, lines, want, c.lines)
		}
	}
}

func TestStatementWords(t *testing.T) {
	for text, want := range map[string]bool{
		"SELECT ROW_COUNT()": true, "show warnings": true, "SHOW COUNT(*) WARNINGS": true, "GET DIAGNOSTICS @n = NUMBER": true,
		"SELECT 1": false, "SHOW TABLES": false,
	} {
		if readsDiagnostics(text) != want {
			t.Errorf("readsDiagnostics(%q) != %v", text, want)
		}
	}
	for text, want := range map[string]bool{
		"use db": true, "/* x */ USE `d`": true, "DROP DATABASE x": true, "drop schema x": true,
		"DROP TABLE x": false, "SELECT 'USE'": false,
	} {
		if movesDatabase(text) != want {
			t.Errorf("movesDatabase(%q) != %v", text, want)
		}
	}
}

func grantsOf(t *testing.T, lines ...string) grants {
	t.Helper()
	set := resultSet{columns: []string{"Grants for x@%"}}
	for _, line := range lines {
		set.rows = append(set.rows, []any{line})
	}
	g, err := decodeGrants(set)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestGrants(t *testing.T) {
	root := grantsOf(t, "GRANT ALL PRIVILEGES ON *.* TO `root`@`%` WITH GRANT OPTION", "GRANT PROXY ON ''@'' TO 'root'@'%' WITH GRANT OPTION")
	if !root.fullCoverage(false) || !root.fullCoverage(true) || !root.canListAll() || !root.isAdministrator() {
		t.Errorf("root: %+v", root)
	}
	if !slices.Equal(root.rights("db", false), []string{"ALL PRIVILEGES on every database"}) {
		t.Errorf("root rights %q", root.rights("db", false))
	}
	if r := root.rights("db", true); len(r) != 1 || !strings.HasPrefix(r[0], "server administration") {
		t.Errorf("root rights, read only %q", r)
	}

	mysqlRoot := grantsOf(t, "GRANT SELECT, INSERT, UPDATE, DELETE, CREATE, DROP, RELOAD, SHUTDOWN, PROCESS, FILE, REFERENCES, INDEX, ALTER, SHOW DATABASES, SUPER, CREATE TEMPORARY TABLES, LOCK TABLES, EXECUTE, REPLICATION SLAVE, REPLICATION CLIENT, CREATE VIEW, SHOW VIEW, CREATE ROUTINE, ALTER ROUTINE, CREATE USER, EVENT, TRIGGER, CREATE TABLESPACE, CREATE ROLE, DROP ROLE ON *.* TO `root`@`%` WITH GRANT OPTION",
		"GRANT APPLICATION_PASSWORD_ADMIN,AUDIT_ABORT_EXEMPT,SHOW_ROUTINE,SYSTEM_USER ON *.* TO `root`@`%` WITH GRANT OPTION")
	if !mysqlRoot.fullCoverage(false) || !mysqlRoot.canListAll() || !mysqlRoot.isAdministrator() {
		t.Errorf("MySQL root: %+v", mysqlRoot)
	}
	if r := mysqlRoot.rights("db", true); slices.Contains(r, "INSERT on every database") || !slices.Contains(r, "SUPER on every database") {
		t.Errorf("read-only rights keep INSERT or lose SUPER: %q", r)
	}

	restricted := grantsOf(t,
		"GRANT USAGE ON *.* TO `u`@`%` IDENTIFIED BY PASSWORD '*0123456789ABCDEF0123456789ABCDEF01234567'",
		"GRANT SELECT ON `app\\_db`.* TO `u`@`%`",
		"GRANT SELECT, INSERT (a, b), UPDATE ON `app_db`.`orders` TO `u`@`%`",
		"GRANT EXECUTE ON PROCEDURE `app_db`.`p` TO `u`@`%`",
		"GRANT SELECT ON `other%`.* TO `u`@`%`",
		"GRANT `role1`@`%` TO `u`@`%`",
	)
	if restricted.fullCoverage(false) || restricted.canListAll() || restricted.isAdministrator() || restricted.unknown != 0 {
		t.Errorf("restricted: %+v", restricted)
	}
	if r := restricted.rights("app_db", false); !slices.Equal(r, []string{"INSERT on table orders", "UPDATE on table orders", "EXECUTE on procedure p"}) {
		t.Errorf("restricted rights %q", r)
	}
	if r := restricted.rights("appXdb", false); len(r) != 0 {
		t.Errorf("an escaped _ matched another name: %q", r)
	}
	if !restricted.lines[4].matchesDatabase("other_things") || restricted.lines[4].matchesDatabase("another") {
		t.Errorf("pattern match")
	}
	for _, line := range restricted.lines {
		for _, privilege := range line.privileges {
			if strings.Contains(privilege, "PASSWORD") || strings.Contains(privilege, "0123456789") {
				t.Errorf("a password hash was read as a privilege: %q", privilege)
			}
		}
	}

	revoked := grantsOf(t, "GRANT ALL PRIVILEGES ON *.* TO `a`@`%`", "REVOKE SELECT ON `secret`.* FROM `a`@`%`")
	if revoked.fullCoverage(false) {
		t.Errorf("a partial revoke left coverage full")
	}
	odd := grantsOf(t, "GRANT ALL PRIVILEGES ON *.* TO `a`@`%`", "SOMETHING NEW ON x")
	if odd.fullCoverage(true) || odd.unknown != 1 {
		t.Errorf("an unknown line left coverage full: %+v", odd)
	}
	readers := grantsOf(t, "GRANT SELECT, SHOW VIEW, TRIGGER, EVENT, SHOW DATABASES ON *.* TO `r`@`%`")
	if !readers.fullCoverage(true) || readers.fullCoverage(false) || !readers.canListAll() {
		t.Errorf("readers: MariaDB full %v, MySQL full %v (MySQL needs SHOW_ROUTINE)", readers.fullCoverage(true), readers.fullCoverage(false))
	}
}

func TestExpressionsAndDefaults(t *testing.T) {
	if got := unescapeMySQL(`concat(_utf8mb4\'a\\\'b\')`); got != `concat(_utf8mb4'a\'b')` {
		t.Errorf("unescape: %s", got)
	}
	if got := quoteLiteral(`it's \ here`); got != `'it\'s \\ here'` {
		t.Errorf("quote: %s", got)
	}
	row := func(values map[string]any) *fields {
		var set resultSet
		var line []any
		for name, value := range values {
			set.columns = append(set.columns, name)
			line = append(line, value)
		}
		set.rows = [][]any{line}
		return fieldsOf("unit", set, 0)
	}
	for _, c := range []struct {
		value      any
		dataType   string
		expression bool
		mariaDB    bool
		want       model.Definition
	}{
		{nil, "int", false, false, absent},
		{"0", "int", false, false, present("0")},
		{"abc", "varchar", false, false, present("'abc'")},
		{"0x6162", "varbinary", false, false, present("0x6162")},
		{"b'101'", "bit", false, false, present("b'101'")},
		{"CURRENT_TIMESTAMP(3)", "timestamp", true, false, present("CURRENT_TIMESTAMP(3)")},
		{`concat(_utf8mb4\'a\')`, "varchar", true, false, present("(concat(_utf8mb4'a'))")},
		{"NULL", "int", false, true, absent},
		{"'NULL'", "varchar", false, true, present("'NULL'")},
		{"current_timestamp()", "timestamp", false, true, present("current_timestamp()")},
	} {
		got := readDefault(row(map[string]any{"column_default": c.value}), column{dataType: c.dataType}, c.expression, c.mariaDB)
		if got != c.want {
			t.Errorf("%v (%s, mariaDB %v): %+v, want %+v", c.value, c.dataType, c.mariaDB, got, c.want)
		}
	}
}

func TestWantedOf(t *testing.T) {
	db := model.DatabaseID("d")
	keys := []model.ObjectKey{
		relationKey(db, "x", model.ClassTable, "t"),
		routineKey(db, "x", model.ClassFunction, "f", "c"),
		constraintKey(db, "x", "t", "UNIQUE", "u"),
		columnKey(db, "x", "t", "a"),
	}
	out, args, err := wantedOf(keys)
	if err != nil {
		t.Fatal(err)
	}
	if out[0].owner != "t" || out[1].owner != "FUNCTION\x00f" || out[2].owner != "t\x00UNIQUE\x00u" || out[3].err == nil {
		t.Errorf("wanted %+v", out)
	}
	if len(args.relations) != objectReadSizes[1] || args.relations[0] != "t" || args.relations[1] != "" {
		t.Errorf("relations are not padded to a fixed size: %d", len(args.relations))
	}
	if _, _, err := wantedOf(nil); err == nil {
		t.Errorf("no keys accepted")
	}
	one, args, _ := wantedOf(keys[:1])
	if len(one) != 1 || len(args.relations) != objectReadSizes[0] {
		t.Errorf("one key: %d names", len(args.relations))
	}
	if keys[0].Namespace != "x" || keys[0].ID != "t" || keys[2].Parent != "t" || keys[2].Signature != "UNIQUE" {
		t.Errorf("keys %+v", keys)
	}
}

func TestRelationClasses(t *testing.T) {
	for tableType, want := range map[string]model.Class{"BASE TABLE": model.ClassTable, "SYSTEM VERSIONED": model.ClassTable, "VIEW": model.ClassView, "SYSTEM VIEW": model.ClassView} {
		if got, ok := relationClass(tableType); !ok || got != want {
			t.Errorf("%s: %s", tableType, got)
		}
	}
	if _, ok := relationClass("SEQUENCE"); ok {
		t.Errorf("a sequence is read as a relation")
	}
	if got, ok := routineClass("PROCEDURE"); !ok || got != model.ClassProcedure {
		t.Errorf("procedure")
	}
	if _, ok := routineClass("PACKAGE"); ok {
		t.Errorf("a package is read as a routine")
	}
}

func TestWithoutPassword(t *testing.T) {
	e := withoutPassword(&model.Error{Kind: model.ErrOther, Message: "failed with s3cret inside"}, "s3cret")
	if strings.Contains(e.Error(), "s3cret") {
		t.Errorf("password kept: %v", e)
	}
}

// MySQL's data dictionary keeps to a snapshot and MariaDB's information_schema
// does not, so their reads are made, and described, in different ways.
func TestReadMethodAndNotePerServer(t *testing.T) {
	mySQL, mariaDB := &serverFacts{serverUUID: "u"}, &serverFacts{mariaDB: true, hostname: "h"}
	if mySQL.readMethod() != model.ReadSnapshot || mariaDB.readMethod() != model.ReadTwoPass {
		t.Errorf("methods %q %q", mySQL.readMethod(), mariaDB.readMethod())
	}
	if !strings.Contains(mySQL.evidenceNote(), "server's UUID") || !strings.Contains(mariaDB.evidenceNote(), "host name, port and data directory") {
		t.Errorf("notes %q / %q", mySQL.evidenceNote(), mariaDB.evidenceNote())
	}
}

package core

import (
	"context"
	"fmt"
	"sort"
	"strings"

	m "troth/internal/model"
)

// V1 and V4 compare the name list and the columns with a second source. What
// that source is, and what it leaves out, differs by engine, so the findings
// are worded and judged by verifyTerms: a healthy database never shows a
// difference that only the second source's own limits make.

// verifyTerms is how Verify words and judges its checks on one engine.
type verifyTerms struct {
	second string // the second source, as findings name it
	// partial is set when the second source leaves out objects and columns
	// for reasons that are no difference: PostgreSQL's information_schema
	// shows only what the login has some right on, and no table without
	// columns. What it shows is compared; what it leaves out is not.
	partial bool
	scope   string   // what a name is unique within
	limits  []string // of V1 and V4
	server  string   // V6's limit about the server name
}

func verifyTermsOf(engine string) verifyTerms {
	switch engine {
	case m.EnginePostgres:
		return verifyTerms{second: "information_schema", partial: true, scope: "a schema",
			limits: []string{"information_schema shows only what this login has some right on, and no table without columns; what it leaves out is not compared. Materialized views are not in it and are read from pg_attribute instead."},
			server: "the server name is the cluster's system identifier, or the address when the login cannot read it; the GUID is the evidence"}
	case m.EngineMySQL:
		return verifyTerms{second: "information_schema, read again", scope: "the database",
			limits: []string{"MySQL has no second catalog: the name list and this check both come from information_schema, read at two times in two sessions, so agreement shows that the reads agree, not that two sources do."},
			server: "the server's host name is shown with the evidence; the GUID holds the server's identity"}
	case m.EngineSQLite:
		return verifyTerms{second: "SQLite's statement compiler", scope: "the database",
			limits: []string{"Each table and view is named in a SELECT that SQLite compiles and never runs; the columns it reports are compared."},
			server: "the server name is the file's full path; the file's identity in the file system is the evidence"}
	}
	return verifyTerms{second: "INFORMATION_SCHEMA", scope: "a schema",
		server: "the server name is shown with the evidence but is not identity evidence on SQL Server"}
}

// titles are the checks' titles, in the order of the view.
func (terms verifyTerms) titles() [6]string {
	return [...]string{
		"V1 The name list against " + terms.second + ", for tables and views",
		"V2 Names the server treats as equal within " + terms.scope + " and class",
		"V3 Each name resolved by the server returns the listed key",
		"V4 Columns of tables and views against " + terms.second + ": name, position and type",
		"V5 Each loaded unit against a fresh read",
		"V6 The database evidence, principal and certificate against what is remembered",
	}
}

// verifySecondSource is V1 and V4.
func (c *Core) verifySecondSource(ctx context.Context, conn m.Conn, capture verifyCapture, namesCheck, columnsCheck *checkResult, findings *verifyFindings) {
	terms := verifyTermsOf(capture.profile.Engine)
	callCtx, cancel := c.callCtx(ctx)
	columns, readEvidence, err := conn.SecondSource(callCtx, capture.ref)
	if err != nil {
		err = c.normalise(callCtx, err)
	}
	cancel()
	if err != nil {
		namesCheck.skip("%s could not be read: %s", terms.second, errorMessage(err))
		columnsCheck.skip("%s could not be read", terms.second)
		return
	}
	if why := acceptFresh(readEvidence, capture); why != "" {
		namesCheck.skip("%s was not used: %s", terms.second, why)
		columnsCheck.skip("%s was not used: %s", terms.second, why)
		return
	}
	namesCheck.limits = append(namesCheck.limits, terms.limits...)
	namesCheck.checked++
	differences, leftOut := v1(*capture.names, columns, terms)
	for _, difference := range differences {
		namesCheck.differ("%s", difference)
	}
	if leftOut > 0 {
		namesCheck.skip("%d table(s) and view(s) of the list are not in %s, which leaves them out without that being a difference", leftOut, terms.second)
	}
	v4(capture, columns, terms, columnsCheck, findings)
}

// qualifiedName is how the second source names an object: it has no ids.
type qualifiedName struct{ schema, name string }

// v1: tables and views in the name list against the second source. It
// returns the differences and how many listed objects a partial source left
// out.
func v1(names m.NamesAndEdges, columns []m.NamedColumn, terms verifyTerms) (out []string, leftOut int) {
	listed := map[qualifiedName]m.Class{}
	for _, object := range names.Objects {
		if hasColumnsInSecondSource(object.Key.Class) {
			listed[qualifiedName{object.Schema, object.Name}] = object.Key.Class
		}
	}
	second := map[qualifiedName]string{}
	for _, column := range columns {
		second[qualifiedName{column.Schema, column.Object}] = column.ObjectType
	}
	for object, class := range listed {
		objectType, ok := second[object]
		switch {
		case !ok && terms.partial:
			leftOut++
		case !ok:
			out = append(out, fmt.Sprintf("%s is listed but not in %s", nameOf(object), terms.second))
		case (class == m.ClassTable) != (objectType == "BASE TABLE"):
			out = append(out, fmt.Sprintf("%s is a %s in the list and %s in %s", nameOf(object), class, objectType, terms.second))
		}
	}
	for object := range second {
		if _, ok := listed[object]; !ok {
			out = append(out, fmt.Sprintf("%s is in %s but not in the list", nameOf(object), terms.second))
		}
	}
	sort.Strings(out)
	return out, leftOut
}

// nameOf is schema.name, or the name alone where the engine has no schemas.
func nameOf(object qualifiedName) string {
	if object.schema == "" {
		return object.name
	}
	return object.schema + "." + object.name
}

// v4 compares the columns of every table and view with the second source:
// those of the name list's outlines, and those of each loaded detail. Name,
// position and type are compared (review 34). The second source carries
// nothing else, and the limit says so.
func v4(capture verifyCapture, columns []m.NamedColumn, terms verifyTerms, result *checkResult, findings *verifyFindings) {
	result.limits = append(result.limits, "compared: column name, position and type; not compared: nullability, collation, identity, defaults and computed definitions")
	compare := columnComparer{second: describeSecondSource(columns), terms: terms}
	if capture.names != nil {
		for _, object := range capture.names.Objects {
			if !hasColumnsInSecondSource(object.Key.Class) {
				continue
			}
			var here []columnFacts
			for _, column := range capture.names.Outlines[object.Key].Columns {
				here = append(here, columnFacts{column.Name, column.Type})
			}
			if finding := compare.columns(object, "in the list", here, result); finding != "" {
				result.differ("%s", finding)
				findings.names = append(findings.names, "Verify V4: "+finding)
			}
		}
	}
	for _, key := range sortedKeys(capture.details) {
		detail := capture.details[key]
		if !hasColumnsInSecondSource(key.Class) {
			continue
		}
		fromDetail := append([]m.Column(nil), detail.Columns...)
		sort.Slice(fromDetail, func(i, j int) bool { return fromDetail[i].Ordinal < fromDetail[j].Ordinal })
		var here []columnFacts
		for _, column := range fromDetail {
			here = append(here, columnFacts{column.Name, column.Type})
		}
		if finding := compare.columns(detail.Object, "here", here, result); finding != "" {
			result.differ("%s", finding)
			findings.details[key] = append(findings.details[key], "Verify V4: "+finding)
		}
	}
	if compare.leftOut > 0 {
		result.skip("%d table(s) and view(s) are not in %s, so their columns were not compared", compare.leftOut, terms.second)
	}
	if compare.hidden > 0 {
		result.skip("%d table(s) and view(s) have columns that %s does not show to this login; the columns it shows were compared in their order", compare.hidden, terms.second)
	}
}

func hasColumnsInSecondSource(class m.Class) bool {
	return class == m.ClassTable || class == m.ClassView
}

// columnFacts is what both sources say of a column, in its place.
type columnFacts struct{ name, typeName string }

func describeColumns(columns []columnFacts) string {
	var words []string
	for i, column := range columns {
		words = append(words, fmt.Sprintf("%s (%d, %s)", column.name, i+1, column.typeName))
	}
	return strings.Join(words, ", ")
}

// describeSecondSource puts each object's columns in their order.
func describeSecondSource(columns []m.NamedColumn) map[qualifiedName][]columnFacts {
	byObject := map[qualifiedName][]m.NamedColumn{}
	for _, column := range columns {
		object := qualifiedName{column.Schema, column.Object}
		byObject[object] = append(byObject[object], column)
	}
	described := map[qualifiedName][]columnFacts{}
	for object, ofObject := range byObject {
		sort.Slice(ofObject, func(i, j int) bool { return ofObject[i].Ordinal < ofObject[j].Ordinal })
		for _, column := range ofObject {
			described[object] = append(described[object], columnFacts{column.Column, column.Type})
		}
	}
	return described
}

// columnComparer compares objects' columns with the second source, and
// counts what a partial source did not let it compare.
type columnComparer struct {
	second          map[qualifiedName][]columnFacts
	terms           verifyTerms
	leftOut, hidden int
}

// columns returns the difference in words, or nothing. It counts the object
// as checked unless a partial source left it out.
func (compare *columnComparer) columns(object m.Object, where string, here []columnFacts, result *checkResult) string {
	there, ok := compare.second[qualifiedName{object.Schema, object.Name}]
	if !ok && compare.terms.partial {
		compare.leftOut++
		return ""
	}
	result.checked++
	switch {
	case equalColumns(here, there):
		return ""
	case compare.terms.partial && len(there) < len(here) && inOrderWithin(there, here):
		compare.hidden++
		return ""
	}
	return fmt.Sprintf("%s: columns %s %s, %s in %s", nameOf(qualifiedName{object.Schema, object.Name}), describeColumns(here), where, describeColumns(there), compare.terms.second)
}

func equalColumns(a, b []columnFacts) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// inOrderWithin reports whether every column of part is in all, the same, in
// the same order: what a login with rights on some columns only is shown.
func inOrderWithin(part, all []columnFacts) bool {
	next := 0
	for _, column := range part {
		for next < len(all) && all[next] != column {
			next++
		}
		if next == len(all) {
			return false
		}
		next++
	}
	return true
}

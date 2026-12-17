package core

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"troth/internal/api"
	"troth/internal/config"
	"troth/internal/dialect/tsql"
	m "troth/internal/model"
)

// verifyEvidence is V6. It reports whether the new session may be used.
func (c *Core) verifyEvidence(ctx context.Context, conn m.Conn, capture verifyCapture, result *checkResult) bool {
	result.limits = append(result.limits, "the server name is shown with the evidence but is not identity evidence on SQL Server")
	callCtx, cancel := c.callCtx(ctx)
	info, listed, err := conn.Server(callCtx)
	if err != nil {
		err = c.normalise(callCtx, err)
	}
	cancel()
	if err != nil {
		result.skip("the server list could not be read: %s", errorMessage(err))
		return false
	}
	result.checked++
	if info.Principal != capture.principal {
		result.differ("the new session's principal is %s, the connection's is %s", info.Principal, capture.principal)
	}
	pinned := capture.profile.TLSPolicy == m.TLSPinFirstUse && capture.profile.PinnedCert != ""
	switch {
	case pinned && info.CertSHA256 != capture.profile.PinnedCert:
		result.differ("the new session saw certificate %s, the remembered one is %s", short(orNone(info.CertSHA256)), short(capture.profile.PinnedCert))
	case info.CertSHA256 != capture.connCert:
		result.differ("the new session saw certificate %s, the connection saw %s", short(orNone(info.CertSHA256)), short(orNone(capture.connCert)))
	}
	var inList *m.DatabaseEvidence
	for i := range listed {
		if listed[i].Name == capture.ref.Name {
			evidence := config.CloneEvidence(listed[i])
			inList = &evidence
		}
	}
	if inList == nil {
		result.differ("the database is not in the new session's server list")
	} else if comparison := compareEvidence(&capture.known, inList); comparison.identity != api.Matching {
		result.differ("server list: %s", strings.Join(append(comparison.diffs, comparison.reason), "; "))
	}
	stamp, ok := c.verifyProbe(ctx, conn, capture, result, "a session in the database")
	if ok && stamp.Principal != capture.principal {
		result.differ("a session in the database runs as %s, the connection as %s", stamp.Principal, capture.principal)
	}
	return len(result.differs) == 0 && len(result.notChecked) == 0
}

// verifyProbe opens a session in the database and compares its evidence with
// what is remembered; differences are recorded in r under the given label.
func (c *Core) verifyProbe(ctx context.Context, conn m.Conn, capture verifyCapture, result *checkResult, label string) (m.Stamp, bool) {
	callCtx, cancel := c.callCtx(ctx)
	stamp, err := conn.Probe(callCtx, capture.ref)
	if err != nil {
		err = c.normalise(callCtx, err)
	}
	cancel()
	if err != nil {
		result.skip("%s could not be opened: %s", label, errorMessage(err))
		return m.Stamp{}, false
	}
	if comparison := compareEvidence(&capture.known, &stamp.Evidence); comparison.identity != api.Matching {
		result.differ("%s: %s", label, strings.Join(append(comparison.diffs, comparison.reason), "; "))
		return stamp, false
	}
	return stamp, true
}

// verifyFreshNames reads the name list in the new session for V5.
func (c *Core) verifyFreshNames(ctx context.Context, conn m.Conn, capture verifyCapture, result *checkResult) *m.NamesAndEdges {
	if capture.names == nil {
		return nil
	}
	callCtx, cancel := c.callCtx(ctx)
	names, readEvidence, err := conn.Names(callCtx, capture.ref)
	if err != nil {
		err = c.normalise(callCtx, err)
	}
	cancel()
	if err != nil {
		result.skip("names: the fresh read failed: %s", errorMessage(err))
		return nil
	}
	names = cloneNames(names)
	if why := acceptFresh(readEvidence, capture); why != "" {
		result.skip("names: the fresh read was not used: %s", why)
		return nil
	}
	fixed, mismatch, invalid := validateNames(names, capture.ref, readEvidence.Header.Coverage, readEvidence.StatementID)
	switch {
	case invalid != nil:
		result.skip("names: the fresh read failed its checks: %s", errorMessage(invalid))
		return nil
	case mismatch != "":
		result.skip("names: the fresh read was not consistent: %s", mismatch)
		return nil
	}
	return &fixed
}

// verifySecondSource is V1 and V4.
func (c *Core) verifySecondSource(ctx context.Context, conn m.Conn, capture verifyCapture, namesCheck, columnsCheck *checkResult, findings *verifyFindings) {
	callCtx, cancel := c.callCtx(ctx)
	columns, readEvidence, err := conn.SecondSource(callCtx, capture.ref)
	if err != nil {
		err = c.normalise(callCtx, err)
	}
	cancel()
	if err != nil {
		namesCheck.skip("INFORMATION_SCHEMA could not be read: %s", errorMessage(err))
		columnsCheck.skip("INFORMATION_SCHEMA could not be read")
		return
	}
	if why := acceptFresh(readEvidence, capture); why != "" {
		namesCheck.skip("INFORMATION_SCHEMA was not used: %s", why)
		columnsCheck.skip("INFORMATION_SCHEMA was not used: %s", why)
		return
	}
	namesCheck.checked++
	for _, difference := range v1(*capture.names, columns) {
		namesCheck.differ("%s", difference)
	}
	v4(capture, columns, columnsCheck, findings)
}

// qualifiedName is how INFORMATION_SCHEMA names an object: it has no ids.
type qualifiedName struct{ schema, name string }

// v1: tables and views in the name list against INFORMATION_SCHEMA.
func v1(names m.NamesAndEdges, columns []m.NamedColumn) []string {
	listed := map[qualifiedName]m.Class{}
	for _, object := range names.Objects {
		if object.Key.Class == m.ClassTable || object.Key.Class == m.ClassView {
			listed[qualifiedName{object.Schema, object.Name}] = object.Key.Class
		}
	}
	second := map[qualifiedName]string{}
	for _, column := range columns {
		second[qualifiedName{column.Schema, column.Object}] = column.ObjectType
	}
	var out []string
	for object, class := range listed {
		objectType, ok := second[object]
		if !ok {
			out = append(out, fmt.Sprintf("%s.%s is listed but not in INFORMATION_SCHEMA", object.schema, object.name))
			continue
		}
		if (class == m.ClassTable) != (objectType == "BASE TABLE") {
			out = append(out, fmt.Sprintf("%s.%s is a %s in the list and %s in INFORMATION_SCHEMA", object.schema, object.name, class, objectType))
		}
	}
	for object := range second {
		if _, ok := listed[object]; !ok {
			out = append(out, fmt.Sprintf("%s.%s is in INFORMATION_SCHEMA but not in the list", object.schema, object.name))
		}
	}
	sort.Strings(out)
	return out
}

// v4 compares the columns of every table and view with INFORMATION_SCHEMA:
// those of the name list's outlines, and those of each loaded detail. Name,
// position and type are compared (review 34). The second source carries nothing
// else, and the limit says so.
func v4(capture verifyCapture, columns []m.NamedColumn, result *checkResult, findings *verifyFindings) {
	result.limits = append(result.limits, "compared: column name, position and type; not compared: nullability, collation, identity, defaults and computed definitions")
	inSecondSource := describeSecondSource(columns)
	if capture.names != nil {
		for _, object := range capture.names.Objects {
			if !hasColumnsInSecondSource(object.Key.Class) {
				continue
			}
			var here []string
			for i, column := range capture.names.Outlines[object.Key].Columns {
				here = append(here, describeColumn(column.Name, i+1, column.Type))
			}
			result.checked++
			if finding := compareColumns(object, "in the list", here, inSecondSource); finding != "" {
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
		var here []string
		for i, column := range fromDetail {
			here = append(here, describeColumn(column.Name, i+1, column.Type))
		}
		result.checked++
		if finding := compareColumns(detail.Object, "here", here, inSecondSource); finding != "" {
			result.differ("%s", finding)
			findings.details[key] = append(findings.details[key], "Verify V4: "+finding)
		}
	}
}

func hasColumnsInSecondSource(class m.Class) bool {
	return class == m.ClassTable || class == m.ClassView
}

func describeColumn(name string, position int, typeName string) string {
	return fmt.Sprintf("%s (%d, %s)", name, position, typeName)
}

// describeSecondSource describes each object's columns in their order.
func describeSecondSource(columns []m.NamedColumn) map[qualifiedName][]string {
	byObject := map[qualifiedName][]m.NamedColumn{}
	for _, column := range columns {
		object := qualifiedName{column.Schema, column.Object}
		byObject[object] = append(byObject[object], column)
	}
	described := map[qualifiedName][]string{}
	for object, ofObject := range byObject {
		sort.Slice(ofObject, func(i, j int) bool { return ofObject[i].Ordinal < ofObject[j].Ordinal })
		for i, column := range ofObject {
			described[object] = append(described[object], describeColumn(column.Column, i+1, column.Type))
		}
	}
	return described
}

// compareColumns returns the difference in words, or nothing.
func compareColumns(object m.Object, where string, here []string, inSecondSource map[qualifiedName][]string) string {
	there := inSecondSource[qualifiedName{object.Schema, object.Name}]
	if slices.Equal(here, there) {
		return ""
	}
	return fmt.Sprintf("%s.%s: columns %s %s, %s in INFORMATION_SCHEMA", object.Schema, object.Name, strings.Join(here, ", "), where, strings.Join(there, ", "))
}

// verifyResolution is V2 and V3. Resolution returns no evidence of its own, so
// the database's evidence is checked by a session opened after it as well as
// the one before (V6); if they disagree, nothing resolved is used (review 21).
func (c *Core) verifyResolution(ctx context.Context, conn m.Conn, capture verifyCapture, uniquenessCheck, resolutionCheck *checkResult) {
	resolved, skipped := c.resolveListedNames(ctx, conn, capture)
	var after checkResult
	if _, ok := c.verifyProbe(ctx, conn, capture, &after, "a session opened after resolution"); !ok {
		why := strings.Join(append(after.differs, after.notChecked...), "; ")
		uniquenessCheck.skip("the database's evidence could not be confirmed after resolution: %s", why)
		resolutionCheck.skip("the database's evidence could not be confirmed after resolution: %s", why)
		return
	}
	checkUniqueness(capture.names.Objects, resolved, uniquenessCheck)
	checkResolution(resolved, resolutionCheck)
	for _, text := range skipped {
		uniquenessCheck.skip("%s", text)
		resolutionCheck.skip("%s", text)
	}
}

// resolution is what the server answered for one listed name.
type resolution struct {
	object m.Object // as listed
	key    m.ObjectKey
	result m.Resolution
}

// resolveListedNames asks the server to resolve each listed name, in key
// order, up to the limit. Triggers and constraints are not resolvable by
// schema and name. It returns the answers and what was not resolved, and why.
func (c *Core) resolveListedNames(ctx context.Context, conn m.Conn, capture verifyCapture) ([]resolution, []string) {
	objects := append([]m.Object(nil), capture.names.Objects...)
	sort.Slice(objects, func(i, j int) bool { return objects[i].Key.ID < objects[j].Key.ID })
	var resolved []resolution
	var skipped []string
	for _, object := range objects {
		switch object.Key.Class {
		case m.ClassTrigger, m.ClassDBTrigger, m.ClassConstraint:
			continue
		}
		if len(resolved)+len(skipped) >= c.limits.VerifyResolveMax {
			skipped = append(skipped, fmt.Sprintf("%s.%s and later names: the limit per Verify is %d", object.Schema, object.Name, c.limits.VerifyResolveMax))
			break
		}
		callCtx, cancel := c.callCtx(ctx)
		key, result, err := conn.Resolve(callCtx, capture.ref, m.QualifiedName{Schema: object.Schema, Name: object.Name})
		if err != nil {
			err = c.normalise(callCtx, err)
		}
		cancel()
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("%s.%s: %s", object.Schema, object.Name, errorMessage(err)))
			continue
		}
		resolved = append(resolved, resolution{object, key, result})
	}
	return resolved, skipped
}

// checkUniqueness is V2: no name appears twice in a schema and class, and no
// two listed objects of one class are the same name to the server (review 34).
func checkUniqueness(listedObjects []m.Object, resolved []resolution, result *checkResult) {
	result.checked++
	result.limits = append(result.limits, "the server decides which names are equal: each listed name is resolved by the server, under the database's collation")
	type groupKey struct {
		schema, name string
		class        m.Class
	}
	exact := map[groupKey]int{}
	listed := map[m.ObjectKey]m.Object{}
	for _, object := range listedObjects {
		exact[groupKey{object.Schema, object.Name, object.Key.Class}]++
		listed[object.Key] = object
	}
	for group, count := range exact {
		if count > 1 {
			result.differ("%s.%s (%s) appears %d times", group.schema, group.name, group.class, count)
		}
	}
	for _, answer := range resolved {
		other, isListed := listed[answer.key]
		sameNameToServer := answer.result == m.ResolvedFound && isListed && answer.key != answer.object.Key && other.Key.Class == answer.object.Key.Class
		if sameNameToServer {
			result.differ("%s.%s and %s.%s are the same name to the server", answer.object.Schema, answer.object.Name, other.Schema, other.Name)
		}
	}
}

// checkResolution is V3: each name resolves to the key it is listed with.
func checkResolution(resolved []resolution, result *checkResult) {
	result.checked += len(resolved)
	for _, answer := range resolved {
		switch {
		case answer.result != m.ResolvedFound:
			result.differs = append(result.differs, fmt.Sprintf("%s.%s: the server reports %s", answer.object.Schema, answer.object.Name, answer.result))
		case answer.key != answer.object.Key:
			result.differs = append(result.differs, fmt.Sprintf("%s.%s: the server resolves it to a different key (%s %s)", answer.object.Schema, answer.object.Name, answer.key.Class, answer.key.ID))
		}
	}
}

// verifyDetails is V5 for held details.
func (c *Core) verifyDetails(ctx context.Context, conn m.Conn, capture verifyCapture, timeoutsLeft *int, result *checkResult, findings *verifyFindings) {
	c.readAgainForVerify(ctx, conn, capture, timeoutsLeft, kindDetail, sortedKeys(capture.details), func(key m.ObjectKey, answer adapterAnswer) {
		held := capture.details[key]
		name := held.Object.Schema + "." + held.Object.Name
		evidence := answer.read.evidence
		if answer.err != nil {
			result.skip("%s: the fresh read failed: %s", name, errorMessage(answer.err))
			return
		}
		if why := acceptFresh(evidence, capture); why != "" {
			result.skip("%s: the fresh read was not used: %s", name, why)
			return
		}
		fresh := *answer.read.detail
		if invalid := validateDetail(fresh, capture.ref, key, evidence.StatementID); invalid != nil {
			result.skip("%s: the fresh read failed its checks: %s", name, errorMessage(invalid))
			return
		}
		result.checked++
		if !reflect.DeepEqual(withoutHints(held), withoutHints(fresh)) {
			result.differ("%s: the detail differs from a fresh read", name)
			findings.details[key] = append(findings.details[key], "Verify V5: differs from a fresh read.")
		}
	})
}

// verifySources is V5 for held source text (review 20).
func (c *Core) verifySources(ctx context.Context, conn m.Conn, capture verifyCapture, timeoutsLeft *int, result *checkResult, findings *verifyFindings) {
	c.readAgainForVerify(ctx, conn, capture, timeoutsLeft, kindSource, sortedKeys(capture.sources), func(key m.ObjectKey, answer adapterAnswer) {
		held := capture.sources[key]
		name := held.Object.Schema + "." + held.Object.Name
		evidence := answer.read.evidence
		if answer.err != nil {
			result.skip("%s source: the fresh read failed: %s", name, errorMessage(answer.err))
			return
		}
		if why := acceptFresh(evidence, capture); why != "" {
			result.skip("%s source: the fresh read was not used: %s", name, why)
			return
		}
		fresh := *answer.read.source
		if invalid := validateSource(fresh, capture.ref, evidence.StatementID); invalid != nil {
			result.skip("%s source: the fresh read failed its checks: %s", name, errorMessage(invalid))
			return
		}
		result.checked++
		held.Object.ModifiedHint, fresh.Object.ModifiedHint = "", ""
		if held != fresh {
			result.differ("%s: the source differs from a fresh read", name)
			findings.sources[key] = append(findings.sources[key], "Verify V5: the source differs from a fresh read.")
		}
	})
}

// readAgainForVerify reads objects in Verify's own session, many at a time, and
// hands each answer to compare. A batch that times out is read in halves while
// timeoutsLeft, which all reads of one Verify share, lasts.
func (c *Core) readAgainForVerify(ctx context.Context, conn m.Conn, capture verifyCapture, timeoutsLeft *int, kind unitKind, keys []m.ObjectKey, compare func(m.ObjectKey, adapterAnswer)) {
	for batch := range slices.Chunk(keys, m.MaxObjectsPerRead) {
		inHalvesOnTimeout(batch, timeoutsLeft, func(part []m.ObjectKey, last bool) (timedOut bool) {
			answers, err := c.callAdapterForMany(ctx, conn, capture.ref, kind, part)
			if isTimeout(err) && !last {
				return true
			}
			for i, key := range part {
				compare(key, answers[i])
			}
			return false
		})
	}
}

func withoutHints(detail m.ObjectDetail) m.ObjectDetail {
	detail.Object.ModifiedHint = ""
	return detail
}

// diffNames lists differences between two name lists: schemas, the default
// schema, objects by key with their outlines, foreign keys by key, and the
// kinds not read (review 20).
func diffNames(held, fresh m.NamesAndEdges) []string {
	var out []string
	if held.DefaultSchema != fresh.DefaultSchema {
		out = append(out, fmt.Sprintf("the default schema is %s here and %s in a fresh read", held.DefaultSchema, fresh.DefaultSchema))
	}
	out = append(out, diffByKey("schema", schemaNames(held.Schemas), schemaNames(fresh.Schemas))...)
	freshObjects := objectNames(fresh.Objects)
	out = append(out, diffByKey("object", objectNames(held.Objects), freshObjects)...)
	for _, object := range held.Objects {
		// An object that lost its last column or parameter has no outline any
		// more, so a missing one is compared as an empty one.
		_, stillListed := freshObjects[object.Key]
		if stillListed && !reflect.DeepEqual(held.Outlines[object.Key], fresh.Outlines[object.Key]) {
			out = append(out, fmt.Sprintf("the columns, keys or parameters of %s.%s differ from a fresh read", object.Schema, object.Name))
		}
	}
	heldEdges, freshEdges := map[m.ObjectKey]m.Edge{}, map[m.ObjectKey]m.Edge{}
	for _, edge := range held.Edges {
		heldEdges[edge.Key] = edge
	}
	for _, edge := range fresh.Edges {
		freshEdges[edge.Key] = edge
	}
	for key, edge := range heldEdges {
		other, ok := freshEdges[key]
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("foreign key %s is held but not in a fresh read", edge.Name))
		case !reflect.DeepEqual(edge, other):
			out = append(out, fmt.Sprintf("foreign key %s differs from a fresh read", edge.Name))
		}
	}
	for key, edge := range freshEdges {
		if _, ok := heldEdges[key]; !ok {
			out = append(out, fmt.Sprintf("foreign key %s is in a fresh read but not held", edge.Name))
		}
	}
	if !reflect.DeepEqual(held.NotRead, fresh.NotRead) {
		out = append(out, "the kinds not read differ from a fresh read")
	}
	sort.Strings(out)
	return out
}

func schemaNames(schemas []m.Schema) map[m.ObjectKey]string {
	out := map[m.ObjectKey]string{}
	for _, schema := range schemas {
		out[schema.Key] = schema.Name
	}
	return out
}

func objectNames(objects []m.Object) map[m.ObjectKey]string {
	out := map[m.ObjectKey]string{}
	for _, object := range objects {
		out[object.Key] = clearName(object)
	}
	return out
}

// clearName is schema.name, with brackets where a dot inside one of the two
// would make the name read as another one.
func clearName(object m.Object) string {
	if strings.ContainsAny(object.Schema+object.Name, ".[]") {
		return tsql.QuoteIdent(object.Schema) + "." + tsql.QuoteIdent(object.Name)
	}
	return object.Schema + "." + object.Name
}

func diffByKey(what string, held, fresh map[m.ObjectKey]string) []string {
	var out []string
	for key, name := range held {
		other, ok := fresh[key]
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("%s %s is held but not in a fresh read", what, name))
		case other != name:
			out = append(out, fmt.Sprintf("%s %s is %s in a fresh read", what, name, other))
		}
	}
	for key, name := range fresh {
		if _, ok := held[key]; !ok {
			out = append(out, fmt.Sprintf("%s %s is in a fresh read but not held", what, name))
		}
	}
	return out
}

func sortedKeys[T any](units map[m.ObjectKey]T) []m.ObjectKey {
	keys := make([]m.ObjectKey, 0, len(units))
	for key := range units {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Class != keys[j].Class {
			return keys[i].Class < keys[j].Class
		}
		return keys[i].ID < keys[j].ID
	})
	return keys
}

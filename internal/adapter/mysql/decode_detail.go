package mysql

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"troth/internal/model"
)

var absent = model.Definition{State: model.DefAbsent}

func present(text string) model.Definition {
	return model.Definition{State: model.DefPresent, Text: text}
}

// unescapeMySQL undoes the escaping MySQL puts on the expressions it shows
// in information_schema (defaults, generation expressions, check clauses,
// functional index parts): each ' and \ of the text as SHOW CREATE writes it
// is preceded by a backslash there (measured on 8.4). MariaDB shows the text
// as written and needs nothing.
func unescapeMySQL(text string) string {
	if !strings.Contains(text, `\`) {
		return text
	}
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+1 < len(text) {
			i++
		}
		out.WriteByte(text[i])
	}
	return out.String()
}

// expressionText is an expression as SHOW CREATE writes it.
func expressionText(text string, mariaDB bool) string {
	if mariaDB {
		return text
	}
	return unescapeMySQL(text)
}

// quoteLiteral writes a string as an SQL literal, as SHOW CREATE does under
// the default sql_mode: ' and \ are escaped with a backslash.
func quoteLiteral(text string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(text) + "'"
}

// column is one row of columnsSelect.
type column struct {
	name, columnType, dataType, collation, extra, comment string
	ordinal                                               int
	nullable, autoIncrement, generated, stored            bool
	defaultValue, computed                                model.Definition
	onUpdate                                              string
	invisible                                             bool
	unknownExtra                                          string // EXTRA words this adapter does not know
}

var onUpdatePattern = regexp.MustCompile(`(?i)\bon update ([a-z_]+(?:\(\d*\))?)`)

// readColumn decodes a column row. EXTRA holds several words: auto_increment,
// DEFAULT_GENERATED (MySQL: the default is an expression), VIRTUAL or STORED
// GENERATED, INVISIBLE, "on update CURRENT_TIMESTAMP". Whatever is left is
// reported, never dropped.
func readColumn(f *fields, mariaDB bool) column {
	c := column{
		name: f.text("name"), columnType: f.text("column_type"), dataType: strings.ToLower(f.text("data_type")),
		collation: f.text("collation_name"), extra: f.text("extra"), comment: f.text("column_comment"),
		ordinal: int(f.integer("ordinal")), nullable: f.flag("nullable"),
	}
	rest := c.extra
	if match := onUpdatePattern.FindStringSubmatch(rest); match != nil {
		c.onUpdate = match[1]
		rest = strings.Replace(rest, match[0], "", 1)
	}
	expressionDefault := false
	for _, word := range []struct {
		text string
		set  func()
	}{
		{"auto_increment", func() { c.autoIncrement = true }},
		{"DEFAULT_GENERATED", func() { expressionDefault = true }},
		{"VIRTUAL GENERATED", func() { c.generated = true }},
		{"STORED GENERATED", func() { c.generated, c.stored = true, true }},
		{"PERSISTENT GENERATED", func() { c.generated, c.stored = true, true }},
		{"INVISIBLE", func() { c.invisible = true }},
	} {
		if at := strings.Index(strings.ToUpper(rest), strings.ToUpper(word.text)); at >= 0 {
			word.set()
			rest = rest[:at] + rest[at+len(word.text):]
		}
	}
	c.unknownExtra = strings.Join(strings.Fields(rest), " ")

	generation := f.text("generation_expression")
	if generation != "" {
		c.generated = true
		c.computed = present(expressionText(generation, mariaDB))
	} else {
		c.computed = absent
	}
	c.defaultValue = readDefault(f, c, expressionDefault, mariaDB)
	return c
}

var currentTimestamp = regexp.MustCompile(`(?i)^current_timestamp(\(\d*\))?$`)

// readDefault returns a column's default as SQL text. No default and
// DEFAULT NULL are the same to the server for a column that takes NULL, and
// information_schema does not tell them apart: both are absent.
//
// MariaDB shows the default as SQL text already ('abc', 1.50,
// current_timestamp(), concat('a','b')) and the word NULL for DEFAULT NULL.
// MySQL shows a literal default as its value, unquoted, and an expression
// default (DEFAULT_GENERATED) escaped (unescapeMySQL); the text is made the
// way SHOW CREATE TABLE writes it: literals quoted except numbers, bits
// (b'101') and bytes (0x6162), expressions in parentheses except
// CURRENT_TIMESTAMP.
func readDefault(f *fields, c column, expression, mariaDB bool) model.Definition {
	if c.generated || f.isNull("column_default") {
		return absent
	}
	value := f.text("column_default")
	if mariaDB {
		if value == "NULL" {
			return absent
		}
		return present(value)
	}
	if expression {
		text := unescapeMySQL(value)
		if currentTimestamp.MatchString(text) {
			return present(text)
		}
		return present("(" + text + ")")
	}
	switch {
	case numericTypes[c.dataType]:
		return present(value)
	case c.dataType == "bit" && strings.HasPrefix(value, "b'"):
		return present(value)
	case binaryTypes[c.dataType] && strings.HasPrefix(value, "0x"):
		return present(value)
	}
	return present(quoteLiteral(value))
}

var numericTypes = map[string]bool{
	"tinyint": true, "smallint": true, "mediumint": true, "int": true, "integer": true, "bigint": true,
	"decimal": true, "numeric": true, "float": true, "double": true, "real": true, "year": true,
}

var binaryTypes = map[string]bool{
	"binary": true, "varbinary": true, "tinyblob": true, "blob": true, "mediumblob": true, "longblob": true,
}

// autoIncrementNumbering says where an AUTO_INCREMENT column's values come from.
const autoIncrementNumbering = "AUTO_INCREMENT: the table's counter, in steps of the server's auto_increment_increment"

// readIndexPart decodes one row of indexesSelect. A part on a column prefix
// is a column part with its PrefixLength. A functional part (MySQL) is its
// expression in parentheses.
func readIndexPart(f *fields, mariaDB bool) model.IndexPart {
	part := model.IndexPart{Descending: f.text("direction") == "D"}
	switch {
	case !f.isNull("column_name") && !f.isNull("sub_part"):
		part.Kind, part.Text, part.PrefixLength = model.PartColumn, f.text("column_name"), int(f.integer("sub_part"))
	case !f.isNull("column_name"):
		part.Kind, part.Text = model.PartColumn, f.text("column_name")
	case !f.isNull("expression"):
		part.Kind, part.Text = model.PartExpression, "("+expressionText(f.text("expression"), mariaDB)+")"
	default:
		part.Kind = model.PartNotAccessible
	}
	return part
}

// ---------------------------------------------------------------- detail

// notShown collects the NotShown sentences of one detail read (§5): every
// feature the read found that model.ObjectDetail has no field for.
type notShown struct{ lines []string }

func (n *notShown) add(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	for _, existing := range n.lines {
		if existing == line {
			return
		}
	}
	n.lines = append(n.lines, line)
}

// detailReader decodes one object's rows of detailSections.
type detailReader struct {
	db       model.DatabaseID
	database string
	mariaDB  bool
	sets     map[string]resultSet
}

func errObjectNotVisible() error {
	return &model.Error{Kind: model.ErrNotFound, Message: "the object was not found or is not visible to this login"}
}

// eachOwn reads a section's rows, refusing a row of another database.
func (r detailReader) eachOwn(section string, read func(f *fields) error, columns ...string) error {
	return each(section, r.sets[section], func(f *fields) error {
		for _, column := range append([]string{"schema_name"}, columns...) {
			if got := f.text(column); got != r.database && f.err == nil {
				return invalidRead("%s: a row of database %q came back in the read of %q", section, got, r.database)
			}
		}
		if f.err != nil {
			return f.err
		}
		return read(f)
	})
}

// single reads the one row of an object's own section; found is false
// when there is none.
func (r detailReader) single(section string, read func(f *fields) error, columns ...string) (found bool, err error) {
	if rows := len(r.sets[section].rows); rows > 1 {
		return false, invalidRead("%s: %d rows for one object", section, rows)
	}
	err = r.eachOwn(section, func(f *fields) error {
		found = true
		return read(f)
	}, columns...)
	return found, err
}

// decode builds the detail of one object. The object's key and name are the
// ones the server reported in this read, not the ones requested (§5.1).
func (r detailReader) decode(object wanted) (model.ObjectDetail, error) {
	detail := model.ObjectDetail{Columns: []model.Column{}, Indexes: []model.Index{}, Checks: []model.Check{}, Triggers: []model.Trigger{},
		Parameters: []model.Parameter{}, Properties: []model.Property{}, NotShown: []string{}}
	lines := &notShown{lines: []string{}}
	var err error
	switch object.group {
	case groupRelation:
		err = r.decodeRelation(&detail, lines)
	case groupRoutine:
		err = r.decodeRoutine(&detail, lines)
	case groupTrigger:
		err = r.decodeTrigger(&detail)
	case groupConstraint:
		err = r.decodeConstraint(&detail, lines)
	}
	if err != nil {
		return model.ObjectDetail{}, err
	}
	detail.NotShown = lines.lines
	return detail, nil
}

// property adds a property when it has a value.
func property(detail *model.ObjectDetail, name, value string) {
	if value != "" {
		detail.Properties = append(detail.Properties, model.Property{Name: name, Value: value})
	}
}

func (r detailReader) decodeRelation(detail *model.ObjectDetail, lines *notShown) error {
	found, err := r.single("relation", func(f *fields) error {
		name, tableType := f.text("name"), f.text("table_type")
		class, ok := relationClass(tableType)
		if !ok {
			return &model.Error{Kind: model.ErrNotFound, Message: fmt.Sprintf("%s is a %s, which this adapter does not read", name, strings.ToLower(tableType))}
		}
		detail.Object = model.Object{Key: relationKey(r.db, r.database, class, name), Name: name, ModifiedHint: f.text("create_time")}
		if class == model.ClassTable {
			property(detail, "Engine", f.text("engine"))
			property(detail, "Row format", f.text("row_format"))
			property(detail, "Collation", f.text("table_collation"))
			property(detail, "Options", f.text("create_options"))
			property(detail, "Comment", f.text("table_comment"))
			if strings.EqualFold(tableType, "SYSTEM VERSIONED") {
				property(detail, "History", "system-versioned: the server keeps every earlier version of each row")
			}
			if strings.Contains(strings.ToLower(f.text("create_options")), "partitioned") {
				lines.add("The table is partitioned; its partitions are not shown here, but its source has them.")
			}
			return nil
		}
		if f.flag("has_view") {
			property(detail, "Definer", f.text("definer"))
			property(detail, "Security", f.text("security_type"))
			property(detail, "Check option", f.text("check_option"))
			property(detail, "Updatable", f.text("is_updatable"))
			property(detail, "Algorithm", f.text("algorithm"))
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return errObjectNotVisible()
	}
	table := detail.Object.Name
	steps := []func() error{
		func() error { return r.decodeColumns(detail, table, lines) },
		func() error { return r.decodeIndexes(detail, table, lines) },
		func() error { return r.decodeChecks(detail, table) },
		func() error { return r.decodeTableTriggers(detail, table) },
		func() error {
			return r.eachOwn("table_foreign_keys", func(f *fields) error {
				name := f.text("name")
				detail.ForeignKeys = append(detail.ForeignKeys, model.ForeignKeyID{ID: name, Name: name})
				return nil
			})
		},
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func (r detailReader) decodeColumns(detail *model.ObjectDetail, table string, lines *notShown) error {
	return r.eachOwn("columns", func(f *fields) error {
		c := readColumn(f, r.mariaDB)
		out := model.Column{
			Key:       columnKey(r.db, r.database, table, c.name),
			Ordinal:   c.ordinal,
			Name:      c.name,
			Type:      c.columnType,
			Nullable:  c.nullable,
			Collation: c.collation,
			Default:   c.defaultValue,
			Computed:  c.computed,
			Persisted: c.stored,
		}
		if c.autoIncrement {
			// MySQL keeps no seed or step for a column: the next value is the
			// table's counter, and the step is a server setting.
			out.Identity = &model.Identity{Numbering: autoIncrementNumbering}
		}
		if c.onUpdate != "" {
			property(detail, "Column "+c.name+": on update", c.onUpdate)
		}
		if c.invisible {
			property(detail, "Column "+c.name, "invisible: SELECT * leaves it out")
		}
		property(detail, "Column "+c.name+": comment", c.comment)
		if c.unknownExtra != "" {
			lines.add("Column %s has the attribute %q, which is not shown.", c.name, c.unknownExtra)
		}
		detail.Columns = append(detail.Columns, out)
		return nil
	})
}

func (r detailReader) decodeIndexes(detail *model.ObjectDetail, table string, lines *notShown) error {
	return r.eachOwn("indexes", func(f *fields) error {
		name := f.text("name")
		if n := len(detail.Indexes); n == 0 || detail.Indexes[n-1].Name != name {
			unique := f.integer("non_unique") == 0
			primary := name == "PRIMARY"
			index := model.Index{
				Key:              indexKey(r.db, r.database, table, name),
				Name:             name,
				Type:             f.text("index_type"),
				Unique:           unique,
				PrimaryKey:       primary,
				UniqueConstraint: unique && !primary, // in MySQL every unique index is a UNIQUE constraint
				Disabled:         strings.EqualFold(f.text("comment"), "disabled"),
				Parts:            []model.IndexPart{},
				Filter:           absent,
			}
			if f.flag("invisible") {
				word := "invisible to the optimizer: kept up to date, never used to plan a query"
				if r.mariaDB {
					word = "ignored by the optimizer: kept up to date, never used to plan a query"
				}
				property(detail, "Index "+name, word)
			}
			property(detail, "Index "+name+": comment", f.text("index_comment"))
			detail.Indexes = append(detail.Indexes, index)
		}
		index := &detail.Indexes[len(detail.Indexes)-1]
		part := readIndexPart(f, r.mariaDB)
		if part.Kind == model.PartNotAccessible {
			lines.add("A part of index %s is neither a column nor an expression this login can read.", name)
		}
		index.Parts = append(index.Parts, part)
		return nil
	}, "index_schema")
}

func (r detailReader) decodeChecks(detail *model.ObjectDetail, table string) error {
	return r.eachOwn("checks", func(f *fields) error {
		name := f.text("name")
		detail.Checks = append(detail.Checks, model.Check{
			Key:        constraintKey(r.db, r.database, table, "CHECK", name),
			Name:       name,
			Definition: present(expressionText(f.text("check_clause"), r.mariaDB)),
			Disabled:   !f.flag("enforced"),
		})
		return nil
	})
}

// decodeTableTriggers lists a table's triggers. MySQL runs triggers of the
// same timing and event in their ACTION_ORDER, which is given as a property
// when there is more than one.
func (r detailReader) decodeTableTriggers(detail *model.ObjectDetail, table string) error {
	type slot struct{ timing, event string }
	count := map[slot]int{}
	type ordered struct {
		name  string
		order int64
		slot  slot
	}
	var all []ordered
	err := r.eachOwn("table_triggers", func(f *fields) error {
		name := f.text("name")
		s := slot{f.text("timing"), f.text("event")}
		count[s]++
		all = append(all, ordered{name, f.integer("action_order"), s})
		detail.Triggers = append(detail.Triggers, model.Trigger{
			Key:    triggerKey(r.db, r.database, table, name, f.text("created")),
			Name:   name,
			Timing: s.timing,
			Events: []string{s.event},
		})
		return nil
	}, "table_schema")
	for _, t := range all {
		if count[t.slot] > 1 {
			property(detail, "Trigger "+t.name+": order", fmt.Sprintf("%d of the %s %s triggers", t.order, t.slot.timing, t.slot.event))
		}
	}
	return err
}

func (r detailReader) decodeRoutine(detail *model.ObjectDetail, lines *notShown) error {
	found, err := r.single("routine", func(f *fields) error {
		name, routineType := f.text("name"), f.text("routine_type")
		class, ok := routineClass(routineType)
		if !ok {
			return &model.Error{Kind: model.ErrNotFound, Message: fmt.Sprintf("%s is a %s, which this adapter does not read", name, strings.ToLower(routineType))}
		}
		detail.Object = model.Object{Key: routineKey(r.db, r.database, class, name, f.text("created")), Name: name, ModifiedHint: f.text("last_altered")}
		property(detail, "Deterministic", f.text("is_deterministic"))
		property(detail, "SQL data access", f.text("sql_data_access"))
		property(detail, "Security", f.text("security_type"))
		property(detail, "Definer", f.text("definer"))
		property(detail, "SQL mode", f.text("sql_mode"))
		property(detail, "Comment", f.text("routine_comment"))
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return errObjectNotVisible()
	}
	return r.eachOwn("parameters", func(f *fields) error {
		detail.Parameters = append(detail.Parameters, readParameter(f))
		return nil
	})
}

func (r detailReader) decodeTrigger(detail *model.ObjectDetail) error {
	found, err := r.single("trigger", func(f *fields) error {
		name, table := f.text("name"), f.text("table_name")
		detail.Object = model.Object{Key: triggerKey(r.db, r.database, table, name, f.text("created")), Name: name, ModifiedHint: f.text("created")}
		property(detail, "Table", table)
		property(detail, "Runs", f.text("timing")+" "+f.text("event"))
		property(detail, "Order", strconv.FormatInt(f.integer("action_order"), 10))
		property(detail, "Definer", f.text("definer"))
		property(detail, "SQL mode", f.text("sql_mode"))
		return nil
	}, "table_schema")
	if err != nil {
		return err
	}
	if !found {
		return errObjectNotVisible()
	}
	return nil
}

func (r detailReader) decodeConstraint(detail *model.ObjectDetail, lines *notShown) error {
	found, err := r.single("constraint", func(f *fields) error {
		name, table, constraintType := f.text("name"), f.text("table_name"), f.text("constraint_type")
		detail.Object = model.Object{Key: constraintKey(r.db, r.database, table, constraintType, name), Name: name}
		property(detail, "Table", table)
		property(detail, "Type", constraintType)
		switch constraintType {
		case "FOREIGN KEY":
			target := f.text("referenced_table")
			if schema := f.text("referenced_schema"); schema != r.database {
				target = schema + "." + target
			}
			property(detail, "References", target)
			property(detail, "On delete", f.text("on_delete"))
			property(detail, "On update", f.text("on_update"))
		case "CHECK":
			if !f.isNull("check_clause") {
				property(detail, "Definition", expressionText(f.text("check_clause"), r.mariaDB))
			}
			if !f.flag("enforced") {
				property(detail, "Enforced", "NO")
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return errObjectNotVisible()
	}
	return nil
}

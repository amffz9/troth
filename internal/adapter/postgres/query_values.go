package postgres

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"

	"troth/internal/model"
)

// Values reach the receiver as the text the server sends: the simple query
// protocol sends every value as text, in the form the session's settings
// give it (transport.go fixes those that matter at login). Only the column
// types need work: the server describes a column by type oid and modifier,
// and the receiver wants the type as SQL writes it.

// builtinType is one of PostgreSQL's own types, whose oid never changes
// (src/include/catalog/pg_type.dat).
type builtinType struct {
	name    string
	numeric bool
	modify  func(name string, modifier int32) string // writes the modifier, if the type has one
}

var builtinTypes = map[uint32]builtinType{
	16:   {name: "boolean"},
	17:   {name: "bytea"},
	18:   {name: `"char"`},
	19:   {name: "name"},
	20:   {name: "bigint", numeric: true},
	21:   {name: "smallint", numeric: true},
	23:   {name: "integer", numeric: true},
	24:   {name: "regproc"},
	25:   {name: "text"},
	26:   {name: "oid", numeric: true},
	28:   {name: "xid"},
	114:  {name: "json"},
	142:  {name: "xml"},
	650:  {name: "cidr"},
	700:  {name: "real", numeric: true},
	701:  {name: "double precision", numeric: true},
	705:  {name: "unknown"},
	774:  {name: "macaddr8"},
	790:  {name: "money", numeric: true},
	829:  {name: "macaddr"},
	869:  {name: "inet"},
	1042: {name: "character", modify: withLength},
	1043: {name: "character varying", modify: withLength},
	1082: {name: "date"},
	1083: {name: "time without time zone", modify: withPrecision},
	1114: {name: "timestamp without time zone", modify: withPrecision},
	1184: {name: "timestamp with time zone", modify: withPrecision},
	1186: {name: "interval"},
	1266: {name: "time with time zone", modify: withPrecision},
	1560: {name: "bit", modify: withBits},
	1562: {name: "bit varying", modify: withBits},
	1700: {name: "numeric", numeric: true, modify: withPrecisionAndScale},
	2202: {name: "regprocedure"},
	2205: {name: "regclass"},
	2206: {name: "regtype"},
	2249: {name: "record"},
	2278: {name: "void"},
	2950: {name: "uuid"},
	3220: {name: "pg_lsn"},
	3614: {name: "tsvector"},
	3615: {name: "tsquery"},
	3802: {name: "jsonb"},
	3904: {name: "int4range"},
	3926: {name: "int8range"},
	3906: {name: "numrange"},
	3908: {name: "tsrange"},
	3910: {name: "tstzrange"},
	3912: {name: "daterange"},
	4089: {name: "regnamespace"},
	4096: {name: "regrole"},
}

// builtinArrays maps an array type's oid to its element's.
var builtinArrays = map[uint32]uint32{
	1000: 16, 1001: 17, 1002: 18, 1003: 19, 1016: 20, 1005: 21, 1007: 23, 1009: 25, 1028: 26,
	199: 114, 143: 142, 651: 650, 1021: 700, 1022: 701, 791: 790, 1040: 829, 1041: 869,
	1014: 1042, 1015: 1043, 1182: 1082, 1183: 1083, 1115: 1114, 1185: 1184, 1187: 1186, 1270: 1266,
	1561: 1560, 1563: 1562, 1231: 1700, 2951: 2950, 3807: 3802,
}

// The modifiers, as format_type writes them (src/backend/utils/adt).
func withLength(name string, modifier int32) string {
	if modifier < 4 {
		return name
	}
	return fmt.Sprintf("%s(%d)", name, modifier-4)
}

func withBits(name string, modifier int32) string {
	if modifier < 0 {
		return name
	}
	return fmt.Sprintf("%s(%d)", name, modifier)
}

func withPrecisionAndScale(name string, modifier int32) string {
	if modifier < 4 {
		return name
	}
	value := modifier - 4
	return fmt.Sprintf("%s(%d,%d)", name, (value>>16)&0xffff, int16(value&0xffff))
}

func withPrecision(name string, modifier int32) string {
	if modifier < 0 {
		return name
	}
	before, zone, _ := strings.Cut(name, " ")
	return fmt.Sprintf("%s(%d) %s", before, modifier, zone)
}

// builtinName writes a type of PostgreSQL's own; ok is false for any other,
// and for an interval with a modifier, whose fields only format_type knows.
func builtinName(oid uint32, modifier int32) (name string, numeric, ok bool) {
	suffix := ""
	if element, isArray := builtinArrays[oid]; isArray {
		oid, suffix = element, "[]"
	}
	known, ok := builtinTypes[oid]
	if !ok || oid == 1186 && modifier >= 0 {
		return "", false, false
	}
	name = known.name
	if known.modify != nil {
		name = known.modify(name, modifier)
	}
	return name + suffix, known.numeric && suffix == "", true
}

// typeNames remembers the names of types that are not PostgreSQL's own, by
// oid and modifier, for one query session.
type typeNames struct {
	mu    sync.Mutex
	known map[[2]int64]string
}

func newTypeNames() *typeNames { return &typeNames{known: map[[2]int64]string{}} }

// lookupWithin bounds the question about a type the adapter does not know.
const lookupWithin = 2 * time.Second

// describeColumns gives each column its name and type. A type that is not
// PostgreSQL's own (a user's enum, an extension's type) is asked of the
// database on a catalog session, once per session; if that fails, the column
// is described by its oid.
func (q *querySession) describeColumns(ctx context.Context, fields []pgproto3.FieldDescription) []model.QueryColumn {
	columns := make([]model.QueryColumn, len(fields))
	var unknown [][2]int64
	for i, field := range fields {
		columns[i].Name = string(field.Name)
		if field.TableOID != 0 {
			columns[i].TableID = strconv.FormatUint(uint64(field.TableOID), 10)
		}
		name, numeric, ok := builtinName(field.DataTypeOID, field.TypeModifier)
		if ok {
			columns[i].Type, columns[i].Numeric = name, numeric
			continue
		}
		key := [2]int64{int64(field.DataTypeOID), int64(field.TypeModifier)}
		q.types.mu.Lock()
		name, seen := q.types.known[key]
		q.types.mu.Unlock()
		if seen {
			columns[i].Type = name
		} else {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		q.lookUpTypes(ctx, unknown)
		for i, field := range fields {
			if columns[i].Type != "" {
				continue
			}
			key := [2]int64{int64(field.DataTypeOID), int64(field.TypeModifier)}
			q.types.mu.Lock()
			name, seen := q.types.known[key]
			q.types.mu.Unlock()
			if !seen {
				name = "type with oid " + strconv.FormatUint(uint64(field.DataTypeOID), 10)
			}
			columns[i].Type = name
		}
	}
	return columns
}

// lookUpTypes asks format_type for the types on a catalog session of the
// same database. Its search path is pg_catalog alone, so a type of the user's
// is written with its schema.
func (q *querySession) lookUpTypes(ctx context.Context, keys [][2]int64) {
	ctx, cancel := context.WithTimeout(ctx, lookupWithin)
	defer cancel()
	statement := "SET search_path = pg_catalog, pg_temp;"
	for _, key := range keys {
		statement += fmt.Sprintf(" SELECT %d::int8 AS type_oid, %d::int8 AS modifier, format_type(%d, %d) AS name;", key[0], key[1], key[0], key[1])
	}
	statement += " RESET search_path;"
	_ = q.conn.withSession(ctx, q.database, func(ctx context.Context, s *session) error {
		sets, err := readAll(ctx, s, statement)
		if err != nil {
			return err
		}
		q.types.mu.Lock()
		defer q.types.mu.Unlock()
		for _, set := range sets {
			if len(set.rows) != 1 {
				continue
			}
			f := fieldsOf("type", set, 0)
			key := [2]int64{f.integer("type_oid"), f.integer("modifier")}
			if name := f.textOrNil("name"); name != nil && f.err == nil {
				q.types.known[key] = *name
			}
		}
		return nil
	})
}

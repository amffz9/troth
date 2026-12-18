package mysql

import (
	"context"
	"fmt"
	"strings"

	"troth/internal/model"
)

// Reading objects: their detail, or their source. One read takes up to
// model.MaxObjectsPerRead objects. MySQL has no object ids that a login can
// read, so a key names its object: class, database, name, and for children
// the table they belong to (keys.go). The rows of each section are taken
// apart object by object, by the columns that name their owner, and on
// MariaDB each object's two passes are compared on their own, so an object
// that changes during the read does not spoil the others.

// objectGroup is the kind of object a section's rows belong to.
type objectGroup int

const (
	groupNone       objectGroup = iota
	groupRelation               // tables and views: one namespace in MySQL
	groupRoutine                // procedures and functions
	groupTrigger                // triggers
	groupConstraint             // primary keys, unique keys, foreign keys and checks
)

// objectReadSizes are the two sizes an object read is sent in: one object, or
// a full read. Lists between them are filled with a name no object has (""),
// so the server sees two fixed texts.
var objectReadSizes = []int{1, model.MaxObjectsPerRead}

// wanted is one requested object: its group and the owner text its rows
// carry (ownerOf).
type wanted struct {
	key   model.ObjectKey
	group objectGroup
	owner string
	err   error // the key does not name an object this read takes
}

// wantedOf works out what each key asks for.
func wantedOf(keys []model.ObjectKey) ([]wanted, readArgs, error) {
	if len(keys) == 0 || len(keys) > model.MaxObjectsPerRead {
		return nil, readArgs{}, &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("one read takes 1 to %d objects, not %d", model.MaxObjectsPerRead, len(keys))}
	}
	var args readArgs
	out := make([]wanted, len(keys))
	for i, key := range keys {
		name := keyName(key)
		w := wanted{key: key}
		switch key.Class {
		case model.ClassTable, model.ClassView:
			w.group, w.owner = groupRelation, ownerText(name)
			args.relations = append(args.relations, name)
		case model.ClassProcedure:
			w.group, w.owner = groupRoutine, ownerText("PROCEDURE", name)
			args.routines = append(args.routines, name)
		case model.ClassFunction:
			w.group, w.owner = groupRoutine, ownerText("FUNCTION", name)
			args.routines = append(args.routines, name)
		case model.ClassTrigger:
			w.group, w.owner = groupTrigger, ownerText(name)
			args.triggers = append(args.triggers, name)
		case model.ClassConstraint:
			w.group, w.owner = groupConstraint, ownerText(key.Parent, key.Signature, name)
			args.constraints = append(args.constraints, name)
		default:
			w.err = &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("a %q key does not name an object this call reads", key.Class)}
		}
		if name == "" && w.err == nil {
			w.err = &model.Error{Kind: model.ErrOther, Message: "the key names no object"}
		}
		out[i] = w
	}
	size := objectReadSizes[0]
	if len(keys) > 1 {
		size = objectReadSizes[1]
	}
	args.relations = padNames(args.relations, size)
	args.routines = padNames(args.routines, size)
	args.triggers = padNames(args.triggers, size)
	args.constraints = padNames(args.constraints, size)
	return out, args, nil
}

// keyName is the name a key gives its object.
func keyName(key model.ObjectKey) string {
	if key.Name != "" {
		return key.Name
	}
	return key.ID
}

// padNames fills a list to size with "", which no object is named.
func padNames(names []string, size int) []string {
	for len(names) < size {
		names = append(names, "")
	}
	return names
}

// ownerText joins the parts that name an object's rows.
func ownerText(parts ...string) string { return strings.Join(parts, "\x00") }

// rowsOf returns, for each section of a pass, the rows of one owner. Without
// rows the columns stay unknown, as in any empty result set.
func rowsOf(sections []section, pass []resultSet, group objectGroup, owner string) ([]resultSet, error) {
	out := make([]resultSet, len(pass))
	for i, set := range pass {
		if sections[i].group != group || len(set.rows) == 0 {
			continue
		}
		index := columnIndex(set)
		positions := make([]int, len(sections[i].owner))
		for j, column := range sections[i].owner {
			position, ok := index[column]
			if !ok {
				return nil, invalidRead("%s: no column %q to tell which object a row belongs to", sections[i].name, column)
			}
			positions[j] = position
		}
		for _, row := range set.rows {
			parts := make([]string, len(positions))
			for j, position := range positions {
				text, ok := row[position].(string)
				if !ok {
					return nil, invalidRead("%s: a row without its owner", sections[i].name)
				}
				parts[j] = text
			}
			if ownerText(parts...) == owner {
				out[i].columns = set.columns
				out[i].rows = append(out[i].rows, row)
			}
		}
	}
	return out, nil
}

// bySection is one pass by section name.
func bySection(sections []section, pass []resultSet) map[string]resultSet {
	sets := map[string]resultSet{}
	for i, s := range sections {
		sets[s.name] = pass[i]
	}
	return sets
}

// Detail reads one object (§4.4). The returned object carries the key and
// name the server reported in this read.
func (c *conn) Detail(ctx context.Context, db model.DatabaseRef, key model.ObjectKey) (model.ObjectDetail, model.ReadEvidence, error) {
	results, evidence, err := c.Details(ctx, db, []model.ObjectKey{key})
	if err != nil {
		return model.ObjectDetail{}, evidence, err
	}
	return results[0].Detail, results[0].Evidence, results[0].Err
}

// Details reads several objects in one read. Results come in the order of
// keys. An error concerns the whole read; an object's own is in its result.
func (c *conn) Details(ctx context.Context, db model.DatabaseRef, keys []model.ObjectKey) ([]model.DetailResult, model.ReadEvidence, error) {
	objects, args, err := wantedOf(keys)
	if err != nil {
		return nil, model.ReadEvidence{}, err
	}
	size := len(args.relations)
	sections := func(facts *serverFacts) []section { return detailSections(facts, size) }
	result, evidence, err := c.runRead(ctx, db.Name, "detail", sections, args)
	if err != nil {
		return nil, evidence, err
	}
	results := make([]model.DetailResult, len(objects))
	for i, object := range objects {
		results[i].Evidence = evidence
		if object.err != nil {
			results[i].Err = object.err
			continue
		}
		first, err := rowsOf(result.sections, result.firstPass, object.group, object.owner)
		if err != nil {
			return nil, evidence, err
		}
		if result.secondPass != nil {
			second, err := rowsOf(result.sections, result.secondPass, object.group, object.owner)
			if err != nil {
				return nil, evidence, err
			}
			results[i].Evidence.PassesMatched, results[i].Evidence.Mismatch = comparePasses(result.sections, first, second)
		}
		if results[i].Evidence.PassesMatched {
			reader := detailReader{db: db.ID, database: db.Name, mariaDB: result.facts.mariaDB, sets: bySection(result.sections, first)}
			results[i].Detail, results[i].Err = reader.decode(object)
		}
	}
	return results, evidence, nil
}

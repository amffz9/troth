package mysql

import (
	"strings"

	"troth/internal/model"
)

// Keys (§4.1). MySQL gives a login no id for an object, so a key names it:
// class, database (Namespace), name, and for an object that belongs to a
// table, the table (Parent). ID repeats the name, as the core expects an id
// to compare. An object dropped and created again under the same name has
// the same key; Created tells them apart where the server keeps a creation
// time that does not move (routines and triggers).
//
// Constraints also carry their type in Signature: MySQL lets a unique key
// and a foreign key, and MariaDB a unique key and a check, of one table share
// a name.
//
// Created is left empty for tables and views. Their CREATE_TIME changes with
// every ALTER TABLE on both engines (measured), and MariaDB keeps none for a
// view, so it is a hint of change (ModifiedHint), not a creation stamp.
// ROUTINES.CREATED does not move on ALTER (LAST_ALTERED does) and
// TRIGGERS.CREATED is set once, to the hundredth of a second.

func relationKey(db model.DatabaseID, database string, class model.Class, name string) model.ObjectKey {
	return model.ObjectKey{DB: db, Class: class, ID: name, Namespace: database, Name: name}
}

func routineKey(db model.DatabaseID, database string, class model.Class, name, created string) model.ObjectKey {
	return model.ObjectKey{DB: db, Class: class, ID: name, Namespace: database, Name: name, Created: created}
}

func triggerKey(db model.DatabaseID, database, table, name, created string) model.ObjectKey {
	return model.ObjectKey{DB: db, Class: model.ClassTrigger, ID: name, Namespace: database, Name: name, Parent: table, Created: created}
}

func constraintKey(db model.DatabaseID, database, table, constraintType, name string) model.ObjectKey {
	return model.ObjectKey{DB: db, Class: model.ClassConstraint, ID: name, Namespace: database, Name: name, Parent: table, Signature: constraintType}
}

func columnKey(db model.DatabaseID, database, table, name string) model.ObjectKey {
	return model.ObjectKey{DB: db, Class: model.ClassColumn, ID: name, Namespace: database, Name: name, Parent: table}
}

func indexKey(db model.DatabaseID, database, table, name string) model.ObjectKey {
	return model.ObjectKey{DB: db, Class: model.ClassIndex, ID: name, Namespace: database, Name: name, Parent: table}
}

// relationClass maps TABLES.TABLE_TYPE to a class. SYSTEM VERSIONED is a
// MariaDB table with history; SYSTEM VIEW is a view of information_schema.
// Sequences (MariaDB) and anything else are not read.
func relationClass(tableType string) (model.Class, bool) {
	switch strings.ToUpper(tableType) {
	case "BASE TABLE", "SYSTEM VERSIONED":
		return model.ClassTable, true
	case "VIEW", "SYSTEM VIEW":
		return model.ClassView, true
	}
	return "", false
}

// routineClass maps ROUTINES.ROUTINE_TYPE to a class. MariaDB's packages are
// not read.
func routineClass(routineType string) (model.Class, bool) {
	switch strings.ToUpper(routineType) {
	case "PROCEDURE":
		return model.ClassProcedure, true
	case "FUNCTION":
		return model.ClassFunction, true
	}
	return "", false
}

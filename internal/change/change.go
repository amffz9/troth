// Package change describes one change of a database's structure, what it
// would do on an engine, and the words for both. It knows no server and sends
// nothing: a dialect (internal/dialect/...) turns a Change and the structure
// as it was read into a Plan, and internal/query runs a plan.
//
// Reading order: change.go (what can be changed, with the inputs of each
// operation), check.go (validation that is the same for every engine),
// plan.go (what a dialect returns, and the interface a dialect has).
package change

import m "troth/internal/model"

// Kind is one operation. Each has its own inputs, below.
type Kind string

const (
	CreateTable    Kind = "create-table"
	RenameTable    Kind = "rename-table"
	DropTable      Kind = "drop-table"
	AddColumn      Kind = "add-column"
	AlterColumn    Kind = "alter-column"
	RenameColumn   Kind = "rename-column"
	DropColumn     Kind = "drop-column"
	AddPrimaryKey  Kind = "add-primary-key"
	DropPrimaryKey Kind = "drop-primary-key"
	AddUnique      Kind = "add-unique"
	DropUnique     Kind = "drop-unique"
	AddForeignKey  Kind = "add-foreign-key"
	DropForeignKey Kind = "drop-foreign-key"
	AddCheck       Kind = "add-check"
	DropCheck      Kind = "drop-check"
	CreateIndex    Kind = "create-index"
	DropIndex      Kind = "drop-index"
)

// Kinds lists every operation, in the order they are offered.
var Kinds = []Kind{
	CreateTable, RenameTable, DropTable,
	AddColumn, AlterColumn, RenameColumn, DropColumn,
	AddPrimaryKey, DropPrimaryKey, AddUnique, DropUnique,
	AddForeignKey, DropForeignKey, AddCheck, DropCheck,
	CreateIndex, DropIndex,
}

// Change is one operation with its inputs. Exactly the field that belongs to
// Kind is set; DropTable has none. Table is the existing table the change is
// about, as the window holds its key; only CreateTable has none.
type Change struct {
	Kind  Kind         `json:"kind"`
	Table *m.ObjectKey `json:"table,omitempty"`

	CreateTable   *NewTable     `json:"createTable,omitempty"`
	RenameTable   *Rename       `json:"renameTable,omitempty"`
	AddColumn     *Column       `json:"addColumn,omitempty"`
	AlterColumn   *ColumnChange `json:"alterColumn,omitempty"`
	RenameColumn  *ColumnRename `json:"renameColumn,omitempty"`
	DropColumn    *Named        `json:"dropColumn,omitempty"`
	AddKey        *Key          `json:"addKey,omitempty"` // a primary key or a unique constraint
	AddForeignKey *ForeignKey   `json:"addForeignKey,omitempty"`
	AddCheck      *Check        `json:"addCheck,omitempty"`
	CreateIndex   *Index        `json:"createIndex,omitempty"`
	Drop          *Named        `json:"drop,omitempty"` // a key, a constraint or an index, by name
}

// NewTable is a table to create, with its columns and primary key.
type NewTable struct {
	Schema  string   `json:"schema"` // empty for an engine without schemas
	Name    string   `json:"name"`
	Columns []Column `json:"columns"`
	// PrimaryKey names columns of Columns, in key order; empty for none.
	PrimaryKey     []string `json:"primaryKey"`
	PrimaryKeyName string   `json:"primaryKeyName"` // empty: the dialect names it
}

// Column is a column to create.
type Column struct {
	Name     string `json:"name"`
	Type     string `json:"type"` // as written in the engine's SQL, such as nvarchar(50)
	Nullable bool   `json:"nullable"`
	// Default is an SQL expression, such as 0 or getdate(); empty for none.
	Default  string    `json:"default"`
	Identity *Identity `json:"identity,omitempty"`
}

// Identity makes the server number new rows. Seed and Increment are whole
// numbers as text; empty means 1.
type Identity struct {
	Seed      string `json:"seed"`
	Increment string `json:"increment"`
}

// Rename gives a table a new name in its schema.
type Rename struct {
	NewName string `json:"newName"`
}

// ColumnChange is a column as it should be after the change. What equals
// the column as it was read is left alone.
type ColumnChange struct {
	Column   string `json:"column"` // its name now
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
	// Default is the default it should have, or empty for none. Where the
	// current default is hidden from the login, empty leaves it as it is.
	Default string `json:"default"`
	// AddIdentity makes an existing column number new rows.
	AddIdentity *Identity `json:"addIdentity,omitempty"`
}

// ColumnRename gives a column a new name.
type ColumnRename struct {
	Column  string `json:"column"`
	NewName string `json:"newName"`
}

// Named names one thing of the table: a column, a key, a constraint, an index.
type Named struct {
	Name string `json:"name"`
}

// Key is a primary key or a unique constraint.
type Key struct {
	Name    string   `json:"name"` // empty: the dialect names it
	Columns []string `json:"columns"`
}

// ForeignKey points from columns of the table to a key of another table, or
// of the same one.
type ForeignKey struct {
	Name       string   `json:"name"` // empty: the dialect names it
	Columns    []string `json:"columns"`
	RefSchema  string   `json:"refSchema"`
	RefTable   string   `json:"refTable"`
	RefColumns []string `json:"refColumns"`
	// OnDelete and OnUpdate are actions in the words of Actions, such as
	// CASCADE; empty is NO ACTION.
	OnDelete string `json:"onDelete"`
	OnUpdate string `json:"onUpdate"`
}

// Check is a check constraint.
type Check struct {
	Name       string `json:"name"` // empty: the dialect names it
	Expression string `json:"expression"`
}

// Index is an index to create.
type Index struct {
	Name    string        `json:"name"` // empty: the dialect names it
	Columns []IndexColumn `json:"columns"`
	Unique  bool          `json:"unique"`
	Include []string      `json:"include"` // columns carried in the index but not ordered by
	Filter  string        `json:"filter"`  // a WHERE condition, for an engine that has filtered indexes
}

// IndexColumn is one key column of an index.
type IndexColumn struct {
	Name       string `json:"name"`
	Descending bool   `json:"descending"`
}

// Words names each operation, for titles and lists.
var Words = map[Kind]string{
	CreateTable:    "Create a table",
	RenameTable:    "Rename a table",
	DropTable:      "Delete a table",
	AddColumn:      "Add a column",
	AlterColumn:    "Change a column",
	RenameColumn:   "Rename a column",
	DropColumn:     "Delete a column",
	AddPrimaryKey:  "Add a primary key",
	DropPrimaryKey: "Delete the primary key",
	AddUnique:      "Add a unique constraint",
	DropUnique:     "Delete a unique constraint",
	AddForeignKey:  "Add a foreign key",
	DropForeignKey: "Delete a foreign key",
	AddCheck:       "Add a check",
	DropCheck:      "Delete a check",
	CreateIndex:    "Add an index",
	DropIndex:      "Delete an index",
}

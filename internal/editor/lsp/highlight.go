package lsp

import (
	"sort"
	"strings"

	"troth/internal/editor/hostsql"
	"troth/internal/sqltext"
)

// tokenClass is what a stretch of SQL is coloured as. The order is that of
// tokenTypes, which an editor is told at initialize.
type tokenClass int

const (
	classKeyword tokenClass = iota
	classString
	classNumber
	classComment
	classOperator
	classVariable
	classFunction
	classType
	classTable  // a table or view the database has; only with a database
	classColumn // a column of such a table
)

// tokenTypes are the names LSP gives the classes; editors have colours for
// each of them.
var tokenTypes = []string{"keyword", "string", "number", "comment", "operator", "variable", "function", "type", "class", "property"}

// colored is a stretch of a document, in bytes, and its class.
type colored struct {
	from, to int
	class    tokenClass
}

// Highlight colours the SQL of a document: all of a SQL file, and in a program
// file the strings that are SQL. It reads the text and nothing else, so it
// needs no database, no binding and no running Troth: the proxy answers with
// it too. Names of tables and columns are left as they are; a file with a
// database gets them coloured on top (withNames). chosen is the dialect the
// file is known to be in, or nil.
func Highlight(languageID, uri, text string, chosen *sqltext.Dialect) []colored {
	doc := &document{uri: uri, lang: languageID, text: text}
	switch languageOf(doc) {
	case langSQL:
		return colorSQL(text, dialectOr(chosen, text))
	case langHost:
		return colorStrings(hostOf(doc), text, chosen)
	}
	return nil
}

// colorStrings colours the strings that are SQL: those marked as SQL and those
// that read as a whole statement (hostsql.Classify). Other strings are left
// alone, so ordinary text is never coloured as SQL.
func colorStrings(host *hostsql.Language, source string, chosen *sqltext.Dialect) []colored {
	var out []colored
	for _, fragment := range host.Fragments(source) {
		isSQL := isMarked(source, fragment) || hostsql.Classify(fragment.SQL) == hostsql.Statement
		if !isSQL {
			continue
		}
		for _, c := range colorSQL(fragment.SQL, dialectOr(chosen, fragment.SQL)) {
			for _, span := range fragment.SourceSpans(c.from, c.to) {
				out = append(out, colored{from: span.From, to: span.To, class: c.class})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].from < out[j].from })
	return out
}

// guessDialect picks how to read a text of which nothing else is known,
// from what only one engine writes. SQL Server is the answer for a text
// that shows nothing.
func guessDialect(text string) *sqltext.Dialect {
	switch {
	case strings.Contains(text, "`"):
		return sqltext.MySQL
	case strings.Contains(text, "$$") || strings.Contains(text, "::"):
		return sqltext.PostgreSQL
	}
	return sqltext.TSQL
}

// colorSQL colours one SQL text. A name is not coloured: without the
// database nothing says whether it is a table, a column or a mistake.
func colorSQL(text string, d *sqltext.Dialect) []colored {
	tokens := d.Tokens(text)
	var out []colored
	prev := sqltext.Token{} // the code token before this one
	for i, token := range tokens {
		class, ok := classOf(d, token, prev, nextCode(tokens, i))
		if ok {
			out = append(out, colored{from: token.Start, to: token.End, class: class})
		}
		if token.Kind != sqltext.Comment {
			prev = token
		}
	}
	return out
}

func nextCode(tokens []sqltext.Token, i int) sqltext.Token {
	for _, token := range tokens[i+1:] {
		if token.Kind != sqltext.Comment {
			return token
		}
	}
	return sqltext.Token{}
}

// punctuation holds a statement together and is not coloured.
var punctuation = map[string]bool{"(": true, ")": true, ",": true, ".": true, ";": true}

func classOf(d *sqltext.Dialect, token, prev, next sqltext.Token) (tokenClass, bool) {
	switch token.Kind {
	case sqltext.Comment:
		return classComment, true
	case sqltext.String:
		return classString, true
	case sqltext.Number:
		return classNumber, true
	case sqltext.Variable:
		return classVariable, true
	case sqltext.Operator:
		return classOperator, !punctuation[token.Text]
	case sqltext.Word:
		return classOfWord(d, token, prev, next)
	}
	return 0, false
}

// classOfWord tells a keyword, a type and a function from a name. A word
// right after a dot or before one is part of a name (o.date, dbo.Orders)
// whatever it spells. After a dot and a space it is not: in "SELECT o. FROM t"
// the name is still being typed, and FROM is the keyword.
func classOfWord(d *sqltext.Dialect, token, prev, next sqltext.Token) (tokenClass, bool) {
	word := strings.ToUpper(token.Text)
	called := next.IsOp("(")
	if prev.IsOp(".") && prev.End == token.Start {
		return classFunction, called // dbo.Total(...)
	}
	if next.IsOp(".") {
		return 0, false
	}
	switch {
	case typeWords[word] && (called || standsWhereATypeDoes(d, prev)):
		return classType, true
	case called && functionKeywords[word]:
		return classFunction, true
	case isKeyword(d, word):
		return classKeyword, true
	case called && !namesATable(prev):
		return classFunction, true
	}
	return 0, false
}

// standsWhereATypeDoes reports a word after a name, a variable, AS or :: ,
// which is where a type is written: Total decimal, @n int, CAST(x AS date).
// SELECT date FROM t has a column there, and is not taken for a type.
func standsWhereATypeDoes(d *sqltext.Dialect, prev sqltext.Token) bool {
	switch prev.Kind {
	case sqltext.Quoted, sqltext.Variable:
		return true
	case sqltext.Word:
		return prev.Is("AS") || !isKeyword(d, strings.ToUpper(prev.Text))
	}
	return prev.IsOp("::")
}

// namesATable reports the word before a table's name where a bracket may
// follow it: INSERT INTO Orders (Id), REFERENCES Orders (Id).
func namesATable(prev sqltext.Token) bool {
	return prev.Is("INTO", "TABLE", "REFERENCES", "ON", "INDEX", "VIEW", "WITH", "UPDATE", "EXISTS")
}

// isKeyword reports a word the dialect reserves, or one that reads as a
// keyword in any of them. Another engine's reserved words are not counted:
// MySQL reserves LINES, which elsewhere is a table like any other.
func isKeyword(d *sqltext.Dialect, upper string) bool {
	return moreKeywords[upper] || d.IsReserved(upper)
}

func wordSet(list string) map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(list) {
		set[word] = true
	}
	return set
}

// moreKeywords are words that read as keywords though not every engine
// reserves them. The reserved words of each come from sqltext.
var moreKeywords = wordSet(`ACTION AFTER ALWAYS ANALYZE AUTO_INCREMENT BEFORE CALL CAST CATCH CHARSET COLUMNS COMMITTED
	CONCURRENTLY CONFLICT DATABASES DELETED DELIMITER DESCRIBE DO DUPLICATE EACH ENGINE EXPLAIN FALSE FILTER FIRST FOLLOWING
	GENERATED GO IGNORE ILIKE INCLUDE INSERTED INSTEAD ISOLATION LANGUAGE LAST LATERAL LEVEL LIMIT LOCK MATCHED MATERIALIZED
	MODIFY NATURAL NEXT NO NOCOUNT NOLOCK NOTHING NULLS OFFSET ONLY PARTITION PRAGMA PRECEDING RANGE RECURSIVE RENAME
	REPEATABLE REPLACE RETURNING RETURNS ROW ROWS SEPARATOR SEQUENCE SERIALIZABLE SHOW SNAPSHOT STORED TABLES TEMP TEMPORARY
	THROW TIES TRUE TRY TRY_CAST UNBOUNDED UNCOMMITTED UNLOCK UNSIGNED USING VACUUM VIRTUAL WINDOW WITHOUT XACT_ABORT`)

// functionKeywords are reserved words that are called like functions.
var functionKeywords = wordSet(`CAST COALESCE CONVERT LEFT NULLIF REPLACE RIGHT TRY_CAST TRY_CONVERT`)

// typeWords are the data types of the engines Troth knows.
var typeWords = wordSet(`BIGINT BIGSERIAL BINARY BIT BLOB BOOL BOOLEAN BYTEA CHAR CHARACTER DATE DATETIME DATETIME2
	DATETIMEOFFSET DECIMAL DOUBLE ENUM FLOAT GEOGRAPHY GEOMETRY HIERARCHYID IMAGE INT INTEGER INTERVAL JSON JSONB LONGBLOB
	LONGTEXT MEDIUMBLOB MEDIUMINT MEDIUMTEXT MONEY NCHAR NTEXT NUMERIC NVARCHAR REAL ROWVERSION SERIAL SMALLDATETIME SMALLINT
	SMALLMONEY SQL_VARIANT TEXT TIME TIMESTAMP TIMESTAMPTZ TINYBLOB TINYINT TINYTEXT UNIQUEIDENTIFIER UUID VARBINARY VARCHAR
	XML`)

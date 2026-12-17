package sqltext

import "strings"

// Block is one query: a SELECT, or the one table of an UPDATE, with the tables
// it reads and the columns it puts out. The parts of a UNION are separate
// blocks, because none sees the tables of another.
type Block struct {
	Parent *Block
	Role   Role
	// Lateral is set for a query after APPLY, which sees the tables before it.
	Lateral bool
	// Name is set for a query defined in WITH.
	Name string
	// Columns are names given in a list, as in x (A, B). They replace the
	// names that the query itself gives.
	Columns []string
	Sources []*Source
	Items   []Item
}

type Role int

const (
	RoleStatement Role = iota // the statement itself
	RoleSubquery              // in an expression; sees the tables of the outer query
	RoleDerived               // used as a table
	RoleWith                  // defined in WITH
)

// Source is something a block reads: a table by name, or a query.
type Source struct {
	Parts    []string // Database, schema, name. A part left out is empty
	Query    *Block   // the query, if it is one
	Function bool     // the name is followed by arguments
	Alias    string
	// Target is the table that a statement changes. It can be the alias of
	// another source: UPDATE o SET ... FROM dbo.Orders AS o.
	Target     bool
	Start, End int // positions in the text, with the alias
}

// Called is the name by which the block knows the source, or "".
func (s *Source) Called() string {
	if s.Alias != "" || len(s.Parts) == 0 {
		return s.Alias
	}
	return s.Parts[len(s.Parts)-1]
}

// Clause is the part of a query a place belongs to.
type Clause int

const (
	ClauseStart Clause = iota
	ClauseSelect
	ClauseFrom
	ClauseOn
	ClauseWhere
	ClauseGroup
	ClauseHaving
	ClauseOrder
	ClauseSet
	ClauseValues
	ClauseExec
	ClauseUse
	ClauseOther // a place with rules that are not known here
)

// State describes the place right after a token.
type State struct {
	Block  *Block
	Clause Clause
	// WantsSource is set where the name of a table comes next.
	WantsSource bool
	// NewName is set after AS, where somebody is making up a name.
	NewName bool
	// TypeName is set where a data type comes next, as in CAST(x AS.
	TypeName bool
	// ColumnList is set in INSERT INTO t (...).
	ColumnList bool
}

// Reading is a statement taken apart.
type Reading struct {
	Statement
	States     []State // one for each token
	Blocks     []*Block
	With       []*Block
	InsertInto *Source // the table of INSERT INTO or MERGE
	Unbalanced bool    // a ) without its (
}

// Read takes a statement apart. It never fails: what it does not understand
// has ClauseOther, or no source where one would be expected.
func Read(statement Statement) *Reading {
	r := &blockReader{Reading: &Reading{Statement: statement, States: make([]State, len(statement.Tokens))}}
	r.push(frame{kind: inQuery, block: r.newBlock(nil, RoleStatement)})
	for r.at = 0; r.at < len(statement.Tokens); r.at++ {
		r.step()
		r.mark(r.at, State{})
	}
	return r.Reading
}

type frameKind int

const (
	inQuery     frameKind = iota // a statement or a query in brackets
	inBrackets                   // an expression in brackets
	inArguments                  // the arguments of a table function
	inCast                       // CAST( ... AS type )
	inColumns                    // INSERT INTO t ( ... )
)

type frame struct {
	kind   frameKind
	block  *Block
	source *Source // the source that the brackets belong to
}

type blockReader struct {
	*Reading
	at     int
	frames []frame

	clause map[*Block]Clause
	wants  bool // a source comes next
	// In WITH: a name is expected, or the query of this block is.
	wantsWithName bool
	with          *Block
}

func (r *blockReader) newBlock(parent *Block, role Role) *Block {
	block := &Block{Parent: parent, Role: role}
	r.Blocks = append(r.Blocks, block)
	return block
}

func (r *blockReader) push(f frame) { r.frames = append(r.frames, f) }
func (r *blockReader) top() *frame  { return &r.frames[len(r.frames)-1] }

func (r *blockReader) token(i int) Token {
	if i < 0 || i >= len(r.Tokens) {
		return Token{}
	}
	return r.Tokens[i]
}

func (r *blockReader) clauseOf(block *Block) Clause { return r.clause[block] }

func (r *blockReader) setClause(clause Clause, wantsSource bool) {
	if r.clause == nil {
		r.clause = map[*Block]Clause{}
	}
	r.clause[r.top().block] = clause
	r.wants = wantsSource
}

// mark notes the state after token i, unless that was done already.
func (r *blockReader) mark(i int, state State) {
	if r.States[i].Block != nil {
		return
	}
	top := r.top()
	state.Block, state.Clause = top.block, r.clauseOf(top.block)
	state.WantsSource = state.WantsSource || (r.wants && !state.NewName)
	state.ColumnList = top.kind == inColumns
	r.States[i] = state
}

func (r *blockReader) step() {
	token := r.token(r.at)
	block := r.top().block
	before := r.at
	switch {
	case token.IsOp("("):
		r.openBracket()
	case token.IsOp(")"):
		r.closeBracket()
	case r.wantsWithName && token.IsName():
		r.wantsWithName = false
		r.with = &Block{Parent: block, Role: RoleWith, Name: token.Name}
	case r.top().kind == inCast && token.Is("AS"):
		r.mark(r.at, State{TypeName: true})
	case r.top().kind == inQuery && r.keyword(token):
	case r.top().kind == inQuery && token.IsOp(","):
		r.comma(block)
	case r.wants && (token.IsName() || token.Kind == Variable):
		r.readSource(token)
	}
	if token.IsOp("(") || token.Is("SELECT") {
		return // it opened a block, or stands before the first item
	}
	if r.clauseOf(block) == ClauseSelect && r.top().block == block {
		r.addToItem(block, r.Tokens[before:r.at+1])
	}
}

// keyword handles the words that begin a clause.
func (r *blockReader) keyword(token Token) bool {
	block := r.top().block
	clause := r.clauseOf(block)
	switch {
	case token.Is("SELECT"):
		if clause != ClauseStart { // after INSERT INTO t, or another SELECT of a procedure
			r.nextPart(block)
		}
		r.with = nil
		r.setClause(ClauseSelect, false)
		r.top().block.Items = []Item{{}}
	case token.Is("UNION", "EXCEPT", "INTERSECT"):
		r.nextPart(block)
	case token.Is("FROM", "JOIN", "APPLY", "USING"):
		r.setClause(ClauseFrom, true)
	case token.Is("INTO"):
		r.setClause(ClauseFrom, r.First != "FETCH")
	case token.Is("UPDATE", "DELETE", "MERGE", "INSERT"):
		if clause == ClauseStart {
			r.setClause(ClauseFrom, true)
		} else {
			r.setClause(ClauseOther, false) // WHEN MATCHED THEN UPDATE, ON DELETE
		}
	case token.Is("WITH"):
		if r.token(r.at + 1).IsOp("(") {
			return false // a hint
		}
		r.wantsWithName = true
	case token.Is("AS"):
		if clause == ClauseSelect {
			r.mark(r.at, State{NewName: true})
		}
		return false // it is part of the item
	case token.Is("ON"):
		r.setClause(ClauseOn, false)
	case token.Is("WHERE"):
		r.setClause(ClauseWhere, false)
	case token.Is("GROUP"):
		r.setClause(ClauseGroup, false)
	case token.Is("HAVING"):
		r.setClause(ClauseHaving, false)
	case token.Is("ORDER"):
		r.setClause(ClauseOrder, false)
	case token.Is("SET"):
		r.setClause(ClauseSet, false)
	case token.Is("VALUES"):
		r.setClause(ClauseValues, false)
	case token.Is("EXEC", "EXECUTE"):
		r.setClause(ClauseExec, false)
	case token.Is("USE"):
		r.setClause(ClauseUse, false)
	case token.Is("OUTPUT", "OPTION", "FOR", "TABLE", "DECLARE", "CREATE", "ALTER", "DROP", "WHEN") && clause != ClauseSelect:
		r.setClause(ClauseOther, false)
	default:
		return false
	}
	return true
}

// nextPart begins another query beside block, with tables of its own.
func (r *blockReader) nextPart(block *Block) {
	next := r.newBlock(block.Parent, block.Role)
	next.Lateral = block.Lateral
	r.top().block = next
	r.wants = false
}

func (r *blockReader) comma(block *Block) {
	switch r.clauseOf(block) {
	case ClauseFrom, ClauseOn:
		r.setClause(ClauseFrom, true)
	case ClauseStart:
		r.wantsWithName = len(r.With) > 0 // WITH a AS (...), b AS (...)
	}
}

func (r *blockReader) openBracket() {
	block, next := r.top().block, r.token(r.at+1)
	previous := r.token(r.at - 1)
	beginsQuery := next.Is("SELECT", "WITH")
	atEnd := r.at == len(r.Tokens)-1
	switch {
	case r.with != nil && !previous.Is("AS"):
		r.with.Columns = r.readNameList()
	case r.with != nil:
		r.with.Parent = nil
		r.Blocks = append(r.Blocks, r.with)
		r.push(frame{kind: inQuery, block: r.with})
		r.with = nil
	case r.wants && (beginsQuery || atEnd):
		inner := r.newBlock(block, RoleDerived)
		inner.Lateral = previous.Is("APPLY")
		r.wants = false
		r.push(frame{kind: inQuery, block: inner, source: &Source{Query: inner, Start: r.token(r.at).Start}})
	case r.wants:
		r.push(frame{kind: inQuery, block: block}) // FROM (a JOIN b ON ...)
	case beginsQuery:
		r.push(frame{kind: inQuery, block: r.newBlock(block, RoleSubquery)})
	case previous.Is("CAST", "TRY_CAST"):
		r.push(frame{kind: inCast, block: block})
	case previous.Is("CONVERT", "TRY_CONVERT"):
		r.push(frame{kind: inBrackets, block: block})
		r.mark(r.at, State{TypeName: true})
	case r.InsertInto != nil && r.InsertInto.End == previous.End:
		r.push(frame{kind: inColumns, block: block})
	case previous.Is("INSERT") && r.First == "MERGE":
		r.push(frame{kind: inColumns, block: block})
	default:
		r.push(frame{kind: inBrackets, block: block})
	}
}

func (r *blockReader) closeBracket() {
	if len(r.frames) == 1 {
		r.Unbalanced = true
		return
	}
	closed := *r.top()
	r.frames = r.frames[:len(r.frames)-1]
	r.wants = false
	switch {
	case closed.source != nil: // a derived table, or the arguments of a function
		r.readAlias(closed.source)
		r.addSource(r.top().block, closed.source)
	case closed.kind == inQuery && closed.block.Role == RoleWith:
		// The block may be a later part of a UNION; the first part has the name.
		for _, block := range r.Blocks {
			if block.Role == RoleWith && block.Name != "" && !r.isWith(block) {
				r.With = append(r.With, block)
			}
		}
	}
}

func (r *blockReader) isWith(block *Block) bool {
	for _, known := range r.With {
		if known == block {
			return true
		}
	}
	return false
}

func (r *blockReader) addSource(block *Block, source *Source) {
	block.Sources = append(block.Sources, source)
}

// readSource reads a name in FROM and what belongs to it.
func (r *blockReader) readSource(first Token) {
	block := r.top().block
	source := &Source{Parts: []string{first.Name}, Start: first.Start, End: first.End}
	r.wants = false
	for r.token(r.at + 1).IsOp(".") {
		r.mark(r.at, State{})
		r.at++
		r.mark(r.at, State{WantsSource: true})
		source.End = r.token(r.at).End
		switch next := r.token(r.at + 1); {
		case next.IsName():
			r.at++
			source.Parts = append(source.Parts, next.Name)
			source.End = next.End
		default: // Database..Table, or a name that is still being typed
			source.Parts = append(source.Parts, "")
		}
	}
	changes := r.First == "INSERT" || r.First == "MERGE" || r.First == "WITH" && r.Has("INSERT", "MERGE")
	switch {
	case changes && r.InsertInto == nil:
		r.InsertInto = source
		if r.Has("MERGE") {
			r.readAlias(source)
			r.addSource(block, source)
		}
		return
	case r.token(r.at + 1).IsOp("("):
		source.Function = true
		r.mark(r.at, State{})
		r.at++
		r.push(frame{kind: inArguments, block: block, source: source})
		return
	}
	source.Target = len(block.Sources) == 0 && r.afterChange()
	r.readAlias(source)
	r.addSource(block, source)
}

// afterChange reports that the source being read is the table that UPDATE or
// DELETE changes.
func (r *blockReader) afterChange() bool {
	for i := r.at; i >= 0; i-- {
		if r.token(i).Is("UPDATE", "DELETE") {
			return true
		}
		if r.token(i).Is("SELECT", "JOIN", "SET") {
			return false
		}
	}
	return false
}

// readAlias reads [AS] name, and for a query also (A, B).
func (r *blockReader) readAlias(source *Source) {
	r.mark(r.at, State{})
	if r.token(r.at + 1).Is("AS") {
		r.at++
		r.mark(r.at, State{NewName: true})
	}
	name := r.token(r.at + 1)
	if !name.IsName() || r.token(r.at+2).IsOp(".") {
		source.End = max(source.End, r.token(r.at).End)
		return
	}
	r.at++
	source.Alias, source.End = name.Name, name.End
	if source.Query != nil && r.token(r.at+1).IsOp("(") {
		r.mark(r.at, State{})
		r.at++
		source.Query.Columns = r.readNameList()
	}
}

// readNameList reads (A, B) from its opening bracket to the closing one.
func (r *blockReader) readNameList() []string {
	var names []string
	for ; r.at < len(r.Tokens); r.at++ {
		token := r.token(r.at)
		r.mark(r.at, State{NewName: !token.IsOp(")")})
		if token.IsName() {
			names = append(names, token.Name)
		}
		if token.IsOp(")") {
			break
		}
	}
	r.at = min(r.at, len(r.Tokens)-1)
	return names
}

// Item is one entry of a select list, without the tokens of queries inside it.
type Item struct{ Tokens []Token }

func (r *blockReader) addToItem(block *Block, tokens []Token) {
	for _, token := range tokens {
		if token.IsOp(",") && r.top().kind == inQuery {
			block.Items = append(block.Items, Item{})
			continue
		}
		last := &block.Items[len(block.Items)-1]
		last.Tokens = append(last.Tokens, token)
	}
}

// Star reports * or x.*, with x as its qualifier.
func (i Item) Star() (qualifier string, ok bool) {
	tokens := i.tokens()
	count := len(tokens)
	if count == 0 || !tokens[count-1].IsOp("*") || (count > 1 && !tokens[count-2].IsOp(".")) {
		return "", false
	}
	if count > 2 {
		return tokens[count-3].Name, true
	}
	return "", true
}

// Column returns the parts of a column's name when the item is nothing else,
// apart from a new name that it may be given.
func (i Item) Column() []string {
	tokens := i.value()
	var parts []string
	for at, token := range tokens {
		if isDot := at%2 == 1; isDot != token.IsOp(".") || (!isDot && !token.IsName()) {
			return nil
		}
		if at%2 == 0 {
			parts = append(parts, token.Name)
		}
	}
	if len(tokens)%2 == 0 {
		return nil
	}
	return parts
}

// Name is the name of the column that the item puts out, or "".
func (i Item) Name() string {
	if name, _ := i.givenName(); name != "" {
		return name
	}
	if parts := i.Column(); len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return ""
}

// givenName returns the new name that an item is given, in any of the ways of
// T-SQL: Id AS Number, Id AS 'Number', Id Number, Number = Id.
func (i Item) givenName() (name string, value []Token) {
	tokens := i.tokens()
	count := len(tokens)
	if count < 2 {
		return "", tokens
	}
	last, previous := tokens[count-1], tokens[count-2]
	canName := last.IsName() || last.Kind == String
	switch {
	case canName && previous.Is("AS"):
		return last.Name, tokens[:count-2]
	case (tokens[0].IsName() || tokens[0].Kind == String) && tokens[1].IsOp("="):
		return tokens[0].Name, tokens[2:]
	case canName && previous.Kind != Operator && !previous.IsKeyword(), canName && previous.IsOp(")"), canName && previous.Is("END", "NULL"):
		return last.Name, tokens[:count-1]
	}
	return "", tokens
}

func (i Item) value() []Token {
	_, value := i.givenName()
	return value
}

// tokens leaves out what stands between SELECT and the first column.
func (i Item) tokens() []Token {
	tokens := i.Tokens
	for len(tokens) > 0 && tokens[0].Is("DISTINCT", "ALL") {
		tokens = tokens[1:]
	}
	if len(tokens) == 0 || !tokens[0].Is("TOP") {
		return tokens
	}
	tokens = tokens[1:]
	if len(tokens) > 0 && tokens[0].IsOp("(") {
		depth := 0
		for at, token := range tokens {
			if token.IsOp("(") {
				depth++
			}
			if token.IsOp(")") {
				depth--
			}
			if depth == 0 {
				tokens = tokens[at+1:]
				break
			}
		}
	} else if len(tokens) > 0 {
		tokens = tokens[1:]
	}
	if len(tokens) > 0 && tokens[0].Is("PERCENT") {
		tokens = tokens[1:]
	}
	if len(tokens) > 1 && tokens[0].Is("WITH") && strings.EqualFold(tokens[1].Text, "TIES") {
		tokens = tokens[2:]
	}
	return tokens
}

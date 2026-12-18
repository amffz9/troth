package postgres

import (
	"context"
	"encoding/hex"
	"fmt"
	"strconv"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"

	"troth/internal/model"
)

// RunWith sends a batch with the values of its parameters, $1, $2 and so on
// in the text (model.ParameterRunner). PostgreSQL takes parameters only in
// the extended protocol, and there only one statement at a time; so the
// batch is cut into its statements as the server would cut it, each is sent
// with Parse, Bind and Execute and the values it names, and one Sync ends
// them all. Before a Sync the statements form one implicit transaction, as
// those of a simple Query do, and the server skips what follows an error.
//
// A value goes as text of no stated type, which the server reads as it reads
// a quoted literal in the same place; bytes go as bytea. Each statement is
// numbered from $1 anew, as the protocol wants, so $3 of the batch may be $1
// of its statement; positions of errors are given back in the batch's terms.
func (q *querySession) RunWith(ctx context.Context, batch model.QueryBatch, receive model.QueryReceiver) error {
	if len(batch.Parameters) == 0 {
		return q.Run(ctx, batch.Text, receive)
	}
	if q.careful {
		if err := q.beCareful(ctx); err != nil {
			return err
		}
	}
	values := map[int]model.QueryParameter{}
	for _, parameter := range batch.Parameters {
		number, err := strconv.Atoi(parameter.Name)
		if err != nil || number < 1 {
			return &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("the parameter %q has no number; PostgreSQL takes $1, $2 and so on", parameter.Name)}
		}
		values[number] = parameter
	}
	pieces := piecesOf(batch.Text)
	var messages []pgproto3.FrontendMessage
	for _, piece := range pieces {
		oids, bound, formats, err := piece.bind(values)
		if err != nil {
			return err
		}
		messages = append(messages,
			&pgproto3.Parse{Query: piece.text, ParameterOIDs: oids},
			&pgproto3.Bind{ParameterFormatCodes: formats, Parameters: bound},
			&pgproto3.Describe{ObjectType: 'P'},
			&pgproto3.Execute{})
	}
	messages = append(messages, &pgproto3.Sync{})
	a := &answer{query: q, ctx: ctx, batch: batch.Text, receive: receive}
	err := q.exchangeMessages(ctx, messages, func(message pgproto3.BackendMessage) error {
		switch message := message.(type) {
		case *pgproto3.ErrorResponse:
			a.inResult = false
			receive.Message(a.serverMessage(placedIn(pieces, a.completed, pgconn.ErrorResponseToPgError(message)), true))
			return nil
		case *pgproto3.NoticeResponse:
			notice := pgconn.ErrorResponseToPgError((*pgproto3.ErrorResponse)(message))
			receive.Message(a.serverMessage(placedIn(pieces, a.completed, notice), false))
			return nil
		case *pgproto3.EmptyQueryResponse:
			a.completed++
			return nil
		}
		return a.handle(message)
	})
	if err == nil {
		err = q.keepUTF8(ctx, receive)
	}
	return err
}

// piece is one statement of a batch, numbered for the extended protocol.
type piece struct {
	text    string
	start   int   // characters of the batch before it
	numbers []int // the batch's number of each of its parameters, in its own order
}

// bytea is the type of a value of bytes; 0 lets the server choose.
const byteaOID = 17

func (p piece) bind(values map[int]model.QueryParameter) (oids []uint32, bound [][]byte, formats []int16, err error) {
	for _, number := range p.numbers {
		value, ok := values[number]
		if !ok {
			return nil, nil, nil, &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("$%d has no value", number)}
		}
		oid := uint32(0)
		var data []byte
		switch value.Kind {
		case model.ParamNull:
		case model.ParamBytes:
			oid = byteaOID
			raw, err := hex.DecodeString(value.Text)
			if err != nil {
				return nil, nil, nil, &model.Error{Kind: model.ErrOther, Message: fmt.Sprintf("the value of $%d is not hex digits", number)}
			}
			data = []byte(`\x` + hex.EncodeToString(raw))
		default:
			data = []byte(value.Text)
		}
		oids, bound, formats = append(oids, oid), append(bound, data), append(formats, 0)
	}
	return oids, bound, formats, nil
}

// piecesOf cuts a batch where the server would (statementStarts) and numbers
// the parameters of each statement from 1.
func piecesOf(batch string) []piece {
	starts := statementStarts(batch)
	var pieces []piece
	for i, start := range starts {
		end := len(batch)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		text, numbers := renumber(batch[start:end])
		pieces = append(pieces, piece{text: text, start: utf8.RuneCountInString(batch[:start]), numbers: numbers})
	}
	return pieces
}

// renumber writes $1, $2 ... for the parameters of one statement, in the
// order they first appear, outside quotes and comments.
func renumber(text string) (string, []int) {
	var out []byte
	var numbers []int
	local := map[int]int{}
	last := 0
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == '-' && i+1 < len(text) && text[i+1] == '-':
			for i < len(text) && text[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(text) && text[i+1] == '*':
			i = skipBlockComment(text, i)
		case c == '\'':
			escapes := i > 0 && (text[i-1] == 'E' || text[i-1] == 'e') && (i < 2 || !isIdentifierByte(text[i-2]))
			i = skipString(text, i, escapes)
		case c == '"':
			i = skipQuoted(text, i, '"')
		case c == '$' && i+1 < len(text) && text[i+1] >= '0' && text[i+1] <= '9' && (i == 0 || !isIdentifierByte(text[i-1])):
			end := i + 1
			for end < len(text) && text[end] >= '0' && text[end] <= '9' {
				end++
			}
			number, _ := strconv.Atoi(text[i+1 : end])
			if local[number] == 0 {
				numbers = append(numbers, number)
				local[number] = len(numbers)
			}
			out = append(out, text[last:i]...)
			out = append(out, fmt.Sprintf("$%d", local[number])...)
			last, i = end, end
		case c == '$':
			i = skipDollar(text, i)
		case isIdentifierByte(c):
			for i < len(text) && (isIdentifierByte(text[i]) || text[i] == '$') {
				i++
			}
		default:
			i++
		}
	}
	return string(append(out, text[last:]...)), numbers
}

// placedIn gives an error's position, counted in the statement that was
// sent, in characters of the whole batch.
func placedIn(pieces []piece, completed int, said *pgconn.PgError) *pgconn.PgError {
	if said.Position > 0 && completed < len(pieces) {
		said.Position += int32(pieces[completed].start)
	}
	return said
}

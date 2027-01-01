package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
)

// describe_object and get_definition are asked about one object with name, or
// about several with names. Both are answered here: the two tools say only
// what they tell of one object.

// maxNames is how many objects one call can ask about.
const maxNames = 8

// objectCall is a call about objects of one database, ready to be answered.
type objectCall struct {
	in      objectArgs
	entry   *entry
	names   api.NamesView
	objects map[m.ObjectKey]m.Object
}

// find finds the object that one name of the call means.
func (c objectCall) find(name string) (m.Object, *objectProblem) {
	return findObject(c.names, c.in.Schema, name, c.in.Class, c.in.Signature, c.entry)
}

// answerObjects answers a call about one object or several. tell says what the
// tool tells of one object, and whole makes that the whole answer, which
// carries what an answer about several says once for all of them.
func answerObjects[T any](ctx context.Context, st Structure, sc *scope, args json.RawMessage,
	tell func(objectCall, m.Object) (T, *objectProblem), whole func(objectCall, T) any) outcome {
	c, refused := readObjectCall(ctx, st, sc, args)
	if refused != nil {
		return *refused
	}
	tellNamed := func(name string) (T, *objectProblem) {
		o, wrong := c.find(name)
		if wrong != nil {
			var nothing T
			return nothing, wrong
		}
		return tell(c, o)
	}
	if len(c.in.Names) > 0 {
		return answerEach(c, tellNamed)
	}
	told, wrong := tellNamed(c.in.Name)
	if wrong != nil {
		return wrong.alone(c.entry)
	}
	return success(whole(c, told), c.entry)
}

// readObjectCall reads the arguments and finds the database they name.
func readObjectCall(ctx context.Context, st Structure, sc *scope, args json.RawMessage) (objectCall, *outcome) {
	var c objectCall
	if err := decodeArgs(args, maxArgumentSize, &c.in); err != nil {
		out := problem(err.Error())
		return c, &out
	}
	e, refused := database(sc, c.in.Database)
	if refused != nil {
		return c, refused
	}
	if wrong := problemOfNames(c.in); wrong != "" {
		out := problem(wrong, e)
		return c, &out
	}
	names, why := heldNames(ctx, st, e)
	if why != nil {
		return c, why
	}
	c.entry, c.names, c.objects = e, names, objectIndex(names)
	return c, nil
}

// problemOfNames says what is wrong with the list of names as a whole, or "".
func problemOfNames(in objectArgs) string {
	switch {
	case len(in.Names) == 0:
		return ""
	case strings.TrimSpace(in.Name) != "":
		return "Give name or names, not both."
	case len(in.Names) > maxNames:
		return fmt.Sprintf("Give at most %d names in one call. This one has %d.", maxNames, len(in.Names))
	case in.Signature != nil:
		return "signature goes with name only. In names, write an overload as name(arguments)."
	}
	return ""
}

// wrongName is the entry of a name that could not be answered for.
type wrongName struct {
	Asked  string `json:"asked"`
	Error  string `json:"error"`
	Detail any    `json:"detail,omitempty"`
}

// answerEach answers for every name of the list, in its order. A name that is
// wrong gets its own problem and leaves the others alone; the answer is an
// error only when no name could be answered for.
func answerEach[T any](c objectCall, tellNamed func(name string) (T, *objectProblem)) outcome {
	entries := []any{}
	wrongOnes := 0
	for _, name := range c.in.Names {
		told, wrong := tellNamed(name)
		if wrong != nil {
			asked, _ := cut(name, maxNameArg)
			entries = append(entries, wrongName{asked, wrong.message, wrong.detail})
			wrongOnes++
			continue
		}
		entries = append(entries, told)
	}
	out := success(struct {
		Notice   string `json:"notice"`
		Database string `json:"database"`
		Objects  []any  `json:"objects"` // one for each name, in the order asked
		Basis    basis  `json:"basis"`
	}{dataNotice, c.entry.handle, entries, basisOf(c.entry)}, c.entry)
	out.result.IsError = out.result.IsError || wrongOnes == len(entries)
	return out
}

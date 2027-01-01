package mcp

import (
	"context"
	"encoding/json"

	m "troth/internal/model"
)

// Foreign-key paths between two tables of one database: the shortest ones,
// walking keys in either direction, over the foreign keys of the held name
// list. Only keys with both ends resolved in this database are walked.

const maxVisited = 50000

type pathEnd struct {
	Schema  string   `json:"schema"`
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
}

type stepOut struct {
	ForeignKey string `json:"foreignKey"`
	// Referencing holds the key; Referenced is the table it refers to.
	Referencing pathEnd `json:"referencing"`
	Referenced  pathEnd `json:"referenced"`
	// Direction is "forward" when the walk goes from the referencing table
	// to the referenced one, "backward" otherwise.
	Direction string `json:"direction"`
	Disabled  bool   `json:"disabled,omitempty"`
}

type pathOut struct {
	Length int       `json:"length"`
	Steps  []stepOut `json:"steps"`
}

// hop is one way along an edge.
type hop struct {
	edge    int
	to      m.ObjectKey
	forward bool
}

type tableArg struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
}

func findRelationships(ctx context.Context, st Structure, sc *scope, args json.RawMessage) outcome {
	var in struct {
		Database  string   `json:"database"`
		From      tableArg `json:"from"`
		To        tableArg `json:"to"`
		MaxLength int      `json:"maxLength"`
	}
	if err := decodeArgs(args, maxArgumentSize, &in); err != nil {
		return problem(err.Error())
	}
	e, refused := database(sc, in.Database)
	if refused != nil {
		return *refused
	}
	maxLen, lengthCapped := in.MaxLength, false
	if maxLen <= 0 {
		maxLen = defaultPathLen
	}
	if maxLen > maxPathLen {
		maxLen, lengthCapped = maxPathLen, true
	}
	names, why := heldNames(ctx, st, e)
	if why != nil {
		return *why
	}
	from, wrong := findObject(names, in.From.Schema, in.From.Name, string(m.ClassTable), nil, e)
	if wrong != nil {
		return wrong.alone(e)
	}
	to, wrong := findObject(names, in.To.Schema, in.To.Name, string(m.ClassTable), nil, e)
	if wrong != nil {
		return wrong.alone(e)
	}
	edges, err := st.MCPEdges(e.ref.Profile, e.ref.Database)
	if err != nil {
		return problem(noNames, e)
	}
	objects := objectIndex(names)

	// The tables each table reaches in one hop.
	next := map[m.ObjectKey][]hop{}
	for i, edge := range edges {
		a, b := edge.From, edge.To
		if a.State != m.EndResolved || b.State != m.EndResolved || a.Key.DB != e.ref.Database || b.Key.DB != e.ref.Database || a.Key == b.Key {
			continue
		}
		if _, ok := objects[a.Key]; !ok {
			continue
		}
		if _, ok := objects[b.Key]; !ok {
			continue
		}
		next[a.Key] = append(next[a.Key], hop{edge: i, to: b.Key, forward: true})
		next[b.Key] = append(next[b.Key], hop{edge: i, to: a.Key, forward: false})
	}

	// Breadth first, remembering every way into a table at its shortest
	// distance, so that all shortest paths can be listed.
	type way struct {
		from m.ObjectKey
		hop  hop
	}
	dist := map[m.ObjectKey]int{from.Key: 0}
	ways := map[m.ObjectKey][]way{}
	layer := []m.ObjectKey{from.Key}
	budgetHit := false
	for depth := 1; depth <= maxLen && len(layer) > 0 && from.Key != to.Key; depth++ {
		if _, done := dist[to.Key]; done {
			break
		}
		var following []m.ObjectKey
		for _, at := range layer {
			for _, h := range next[at] {
				d, seen := dist[h.to]
				if !seen {
					if len(dist) >= maxVisited {
						budgetHit = true
						continue
					}
					dist[h.to] = depth
					following = append(following, h.to)
					d = depth
				}
				if d == depth {
					ways[h.to] = append(ways[h.to], way{from: at, hop: h})
				}
			}
		}
		layer = following
	}

	paths := []pathOut{}
	truncated := budgetHit
	if _, ok := dist[to.Key]; ok && from.Key != to.Key {
		// Walk back from the target; each list of hops is a path reversed.
		var walk func(at m.ObjectKey, back []hop)
		walk = func(at m.ObjectKey, back []hop) {
			if len(paths) >= maxPaths {
				truncated = true
				return
			}
			if at == from.Key {
				p := pathOut{Length: len(back), Steps: []stepOut{}}
				for i := len(back) - 1; i >= 0; i-- {
					p.Steps = append(p.Steps, stepOf(edges[back[i].edge], back[i].forward, objects))
				}
				paths = append(paths, p)
				return
			}
			for _, w := range ways[at] {
				walk(w.from, append(back[:len(back):len(back)], w.hop))
			}
		}
		walk(to.Key, nil)
	}
	message := ""
	switch {
	case from.Key == to.Key:
		message = "The two tables are the same."
	case len(paths) == 0:
		message = "No foreign-key path within the length asked for was found among the foreign keys Troth holds."
		if e.held.Coverage != m.CoverageFull {
			message += " This login may not see every table or key."
		}
	}
	return success(struct {
		Notice       string    `json:"notice"`
		Database     string    `json:"database"`
		From         objectRef `json:"from"`
		To           objectRef `json:"to"`
		MaxLength    int       `json:"maxLength"`
		LengthCapped bool      `json:"lengthCapped,omitempty"`
		Found        bool      `json:"found"`
		Paths        []pathOut `json:"paths"`
		Truncated    bool      `json:"truncated"`
		Message      string    `json:"message,omitempty"`
		Basis        basis     `json:"basis"`
	}{dataNotice, e.handle, refOf(from), refOf(to), maxLen, lengthCapped, len(paths) > 0, paths, truncated, message, basisOf(e)}, e)
}

func stepOf(edge m.Edge, forward bool, objects map[m.ObjectKey]m.Object) stepOut {
	end := func(x m.EdgeEnd) pathEnd {
		o := objects[x.Key]
		cols := x.Columns
		if cols == nil {
			cols = []string{}
		}
		return pathEnd{Schema: o.Schema, Name: o.Name, Columns: cols}
	}
	direction := "backward"
	if forward {
		direction = "forward"
	}
	return stepOut{ForeignKey: edge.Name, Referencing: end(edge.From), Referenced: end(edge.To), Direction: direction, Disabled: edge.Disabled}
}

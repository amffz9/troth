package mcp

import (
	"sort"
	"strings"

	"troth/internal/api"
	m "troth/internal/model"
)

// Names as an assistant gives them: written as SQL writes them, or nearly
// right. Both are answered from the names of the one database asked about.

// writtenParts splits a name written as SQL writes it, such as dbo.Orders,
// [dbo].[Orders] or `shop`.`orders`, at the dots outside brackets and quotes,
// and takes the brackets and quotes away. ok is false for any other text.
// Inside brackets or quotes, the closing mark twice is that mark in the name.
func writtenParts(text string) (parts []string, ok bool) {
	closers := map[byte]byte{'[': ']', '"': '"', '`': '`'}
	rest := strings.TrimSpace(text)
	for {
		if rest == "" {
			return nil, false // nothing, or nothing after a dot
		}
		var part string
		if closer, quoted := closers[rest[0]]; quoted {
			var closed bool
			if part, rest, closed = quotedPart(rest[1:], closer); !closed {
				return nil, false
			}
		} else {
			end := strings.IndexByte(rest, '.')
			if end < 0 {
				end = len(rest)
			}
			part, rest = rest[:end], rest[end:]
		}
		parts = append(parts, part)
		if rest == "" {
			return parts, true
		}
		if rest[0] != '.' {
			return nil, false
		}
		// Database..Table leaves the schema out: the part between is empty.
		if rest = rest[1:]; strings.HasPrefix(rest, ".") {
			parts, rest = append(parts, ""), rest[1:]
		}
	}
}

// quotedPart reads a name up to its closing mark, and returns what follows it.
func quotedPart(text string, closer byte) (name, after string, closed bool) {
	var read strings.Builder
	for i := 0; i < len(text); i++ {
		switch {
		case text[i] != closer:
			read.WriteByte(text[i])
		case i+1 < len(text) && text[i+1] == closer:
			read.WriteByte(closer)
			i++
		default:
			return read.String(), text[i+1:], true
		}
	}
	return "", "", false
}

// reading is one way to take a written name. An empty schema leaves it open.
type reading struct{ schema, name string }

// readings are the ways to take a name written as SQL writes it, the likeliest
// first. other is set when it names a database other than the one asked about.
func readings(text, database string) (list []reading, other bool) {
	parts, ok := writtenParts(text)
	if !ok {
		return nil, false
	}
	switch len(parts) {
	case 1:
		return []reading{{name: parts[0]}}, false
	case 2:
		list = []reading{{schema: parts[0], name: parts[1]}}
		if strings.EqualFold(parts[0], database) {
			list = append(list, reading{name: parts[1]}) // database.name, as MySQL writes it
		}
		return list, false
	case 3:
		if !strings.EqualFold(parts[0], database) {
			return nil, true
		}
		return []reading{{schema: parts[1], name: parts[2]}}, false
	}
	return nil, false
}

// maxSimilar is how many close names an answer offers.
const maxSimilar = 5

// similarNames are the held names closest to one that was not found, the
// closest first: the same name in another schema, a slip of the keys, or a
// name that holds the one asked for. Constraints are offered only when a
// constraint was asked for.
func similarNames(names api.NamesView, name, class string) []objectRef {
	asked := strings.ToLower(name)
	slips := min(3, max(1, len(asked)/3)) // how many wrong letters still count as a slip
	type scored struct {
		object m.Object
		score  int
	}
	var found []scored
	for _, row := range names.Objects {
		o := row.Object
		if class != "" && string(o.Key.Class) != class || class == "" && o.Key.Class == m.ClassConstraint {
			continue
		}
		held := strings.ToLower(o.Name)
		if distance := editDistance(asked, held, slips); distance <= slips {
			found = append(found, scored{o, distance})
		} else if len(asked) >= 3 && strings.Contains(held, asked) {
			found = append(found, scored{o, slips + len(held) - len(asked)})
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if a.score != b.score {
			return a.score < b.score
		}
		if a.object.Name != b.object.Name {
			return a.object.Name < b.object.Name
		}
		return a.object.Schema < b.object.Schema
	})
	similar := []objectRef{}
	for _, s := range found[:min(len(found), maxSimilar)] {
		similar = append(similar, refOf(s.object))
	}
	return similar
}

// editDistance counts the letters to add, remove or replace to make b of a.
// It returns more than limit as soon as the lengths alone differ by more.
func editDistance(a, b string, limit int) int {
	if len(a)-len(b) > limit || len(b)-len(a) > limit {
		return limit + 1
	}
	// row[j] is the distance between the part of a read so far and b[:j].
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(a); i++ {
		diagonal := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			replace := diagonal
			if a[i-1] != b[j-1] {
				replace++
			}
			diagonal = row[j]
			row[j] = min(replace, row[j]+1, row[j-1]+1)
		}
	}
	return row[len(b)]
}

package tsql

import (
	"fmt"
	"sort"
	"strings"

	m "troth/internal/model"
)

func (g *generator) addIndexes(indexes []m.Index) {
	sorted := append([]m.Index(nil), indexes...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Key.ID < sorted[j].Key.ID })
	for _, index := range sorted {
		isConstraint := index.PrimaryKey || index.UniqueConstraint
		switch {
		case isConstraint:
			g.addKeyConstraint(index)
		case strings.EqualFold(index.Type, "HEAP"):
			// A heap is the absence of a clustered index: nothing to create.
		default:
			g.addIndex(index)
		}
	}
}

func (g *generator) addKeyConstraint(index m.Index) {
	kind := "UNIQUE"
	if index.PrimaryKey {
		kind = "PRIMARY KEY"
	}
	clustering, known := indexClustering(index.Type)
	if !known {
		g.note(fmt.Sprintf("constraint %s has index type %q, which is not generated", QuoteIdent(index.Name), index.Type))
		return
	}
	keys, _ := g.indexParts(index)
	g.element(fmt.Sprintf("CONSTRAINT %s %s %s (%s)", QuoteIdent(index.Name), kind, clustering, keys))
	if index.Disabled {
		g.statement(fmt.Sprintf("ALTER INDEX %s ON %s DISABLE", QuoteIdent(index.Name), g.table))
	}
}

func (g *generator) addIndex(index m.Index) {
	clustering, known := indexClustering(index.Type)
	if !known {
		g.note(fmt.Sprintf("index %s has type %q, which is not generated", QuoteIdent(index.Name), index.Type))
		return
	}
	keys, included := g.indexParts(index)
	unique := ""
	if index.Unique {
		unique = "UNIQUE "
	}
	text := fmt.Sprintf("CREATE %s%s INDEX %s ON %s (%s)", unique, clustering, QuoteIdent(index.Name), g.table, keys)
	if included != "" {
		text += " INCLUDE (" + included + ")"
	}
	switch index.Filter.State {
	case m.DefPresent:
		text += " WHERE " + index.Filter.Text
	case m.DefHidden:
		text += " /* filter hidden */"
		g.note(fmt.Sprintf("the filter of index %s is hidden from this login", QuoteIdent(index.Name)))
	}
	g.statement(text)
	if index.Disabled {
		g.statement(fmt.Sprintf("ALTER INDEX %s ON %s DISABLE", QuoteIdent(index.Name), g.table))
	}
}

func indexClustering(engineType string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(engineType)) {
	case "CLUSTERED":
		return "CLUSTERED", true
	case "NONCLUSTERED", "":
		return "NONCLUSTERED", true
	}
	return "", false
}

// indexParts returns the key list and the INCLUDE list of an index.
func (g *generator) indexParts(index m.Index) (keys, included string) {
	var keyParts, includedParts []string
	for _, part := range index.Parts {
		var text string
		switch part.Kind {
		case m.PartColumn:
			text = QuoteIdent(part.Text)
		case m.PartExpression:
			text = part.Text
		default:
			text = "/* not accessible */"
			g.note(fmt.Sprintf("a part of index %s is not accessible to this login", QuoteIdent(index.Name)))
		}
		if part.Included {
			includedParts = append(includedParts, text)
			continue
		}
		if part.Descending {
			text += " DESC"
		} else {
			text += " ASC"
		}
		keyParts = append(keyParts, text)
	}
	return strings.Join(keyParts, ", "), strings.Join(includedParts, ", ")
}

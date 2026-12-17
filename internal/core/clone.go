package core

import (
	"troth/internal/config"
	m "troth/internal/model"
)

// The core copies every value that holds a slice or a pointer when it
// receives it from the adapter and when it returns it in a view, so neither
// side can change what the other holds (review 8).

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	return append([]string{}, in...)
}

func cloneEvidencePtr(evidence *m.DatabaseEvidence) *m.DatabaseEvidence {
	if evidence == nil {
		return nil
	}
	copied := config.CloneEvidence(*evidence)
	return &copied
}

func cloneReadEvidence(readEvidence m.ReadEvidence) m.ReadEvidence {
	readEvidence.Header.Evidence = config.CloneEvidence(readEvidence.Header.Evidence)
	readEvidence.Trailer.Evidence = config.CloneEvidence(readEvidence.Trailer.Evidence)
	return readEvidence
}

func cloneEdge(edge m.Edge) m.Edge {
	edge.From.Columns = cloneStrings(edge.From.Columns)
	edge.To.Columns = cloneStrings(edge.To.Columns)
	return edge
}

func cloneEdges(in []m.Edge) []m.Edge {
	if in == nil {
		return nil
	}
	out := make([]m.Edge, len(in))
	for i, edge := range in {
		out[i] = cloneEdge(edge)
	}
	return out
}

// cloneNames shares the outlines: they are the bulk of a name list, and nobody
// changes them once a read has returned them (model.NamesAndEdges).
func cloneNames(names m.NamesAndEdges) m.NamesAndEdges {
	if names.Schemas != nil {
		names.Schemas = append([]m.Schema{}, names.Schemas...)
	}
	if names.Objects != nil {
		names.Objects = append([]m.Object{}, names.Objects...)
	}
	if names.NotRead != nil {
		names.NotRead = append([]m.UnreadKind{}, names.NotRead...)
	}
	names.Edges = cloneEdges(names.Edges)
	return names
}

func cloneDetail(detail m.ObjectDetail) m.ObjectDetail {
	if detail.Columns != nil {
		columns := make([]m.Column, len(detail.Columns))
		for i, column := range detail.Columns {
			if column.Identity != nil {
				identity := *column.Identity
				column.Identity = &identity
			}
			columns[i] = column
		}
		detail.Columns = columns
	}
	if detail.Indexes != nil {
		indexes := make([]m.Index, len(detail.Indexes))
		for i, index := range detail.Indexes {
			if index.Parts != nil {
				index.Parts = append([]m.IndexPart{}, index.Parts...)
			}
			indexes[i] = index
		}
		detail.Indexes = indexes
	}
	if detail.Checks != nil {
		detail.Checks = append([]m.Check{}, detail.Checks...)
	}
	if detail.ForeignKeys != nil {
		detail.ForeignKeys = append([]m.ForeignKeyID{}, detail.ForeignKeys...)
	}
	if detail.Triggers != nil {
		triggers := make([]m.Trigger, len(detail.Triggers))
		for i, trigger := range detail.Triggers {
			trigger.Events = cloneStrings(trigger.Events)
			triggers[i] = trigger
		}
		detail.Triggers = triggers
	}
	if detail.Parameters != nil {
		detail.Parameters = append([]m.Parameter{}, detail.Parameters...)
	}
	if detail.Properties != nil {
		detail.Properties = append([]m.Property{}, detail.Properties...)
	}
	detail.NotShown = cloneStrings(detail.NotShown)
	return detail
}

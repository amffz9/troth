package core

import (
	"slices"

	"troth/internal/config"
	m "troth/internal/model"
)

// The core copies every value that holds a slice or a pointer when it
// receives it from the adapter and when it returns it in a view, so neither
// side can change what the other holds (review 8).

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
	edge.From.Columns = slices.Clone(edge.From.Columns)
	edge.To.Columns = slices.Clone(edge.To.Columns)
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
	names.Schemas = slices.Clone(names.Schemas)
	names.Objects = slices.Clone(names.Objects)
	names.NotRead = slices.Clone(names.NotRead)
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
			index.Parts = slices.Clone(index.Parts)
			indexes[i] = index
		}
		detail.Indexes = indexes
	}
	detail.Checks = slices.Clone(detail.Checks)
	detail.ForeignKeys = slices.Clone(detail.ForeignKeys)
	if detail.Triggers != nil {
		triggers := make([]m.Trigger, len(detail.Triggers))
		for i, trigger := range detail.Triggers {
			trigger.Events = slices.Clone(trigger.Events)
			triggers[i] = trigger
		}
		detail.Triggers = triggers
	}
	detail.Parameters = slices.Clone(detail.Parameters)
	detail.Properties = slices.Clone(detail.Properties)
	detail.NotShown = slices.Clone(detail.NotShown)
	return detail
}

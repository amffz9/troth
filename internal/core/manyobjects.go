package core

import (
	"context"
	"errors"
	"fmt"

	m "troth/internal/model"
)

// Reading many objects in one adapter call, as Verify does.

// timeoutsPerRun bounds how often one Verify splits a batch that timed out, so
// that a database full of locks cannot keep it waiting for hours.
const timeoutsPerRun = 20

// inHalvesOnTimeout calls read with all items. When it reports a timeout, the
// two halves are read on their own, and so on, for as long as timeoutsLeft
// lasts. last tells read that it will not be asked again for these items.
func inHalvesOnTimeout[T any](items []T, timeoutsLeft *int, read func(items []T, last bool) (timedOut bool)) {
	last := len(items) == 1 || *timeoutsLeft == 0
	if timedOut := read(items, last); last || !timedOut {
		return
	}
	*timeoutsLeft--
	half := len(items) / 2
	inHalvesOnTimeout(items[:half], timeoutsLeft, read)
	inHalvesOnTimeout(items[half:], timeoutsLeft, read)
}

func isTimeout(err error) bool {
	var modelErr *m.Error
	return errors.As(err, &modelErr) && (modelErr.Kind == m.ErrLockTimeout || modelErr.Kind == m.ErrDeadline)
}

// callAdapterForMany reads objects in one adapter call with a deadline. It
// returns an answer for each key. An error of the whole call is returned and is
// also in every answer. Errors are normalised.
func (c *Core) callAdapterForMany(ctx context.Context, conn m.Conn, ref m.DatabaseRef, kind unitKind, keys []m.ObjectKey) ([]adapterAnswer, error) {
	callCtx, cancel := c.callCtx(ctx)
	defer cancel()
	var answers []adapterAnswer
	var evidence m.ReadEvidence
	var err error
	switch {
	case conn == nil:
		err = errNoConnection
	case kind == kindDetail:
		var results []m.DetailResult
		results, evidence, err = conn.Details(callCtx, ref, keys)
		for _, result := range results {
			answers = append(answers, detailAnswer(result.Detail, result.Evidence, result.Err))
		}
	case kind == kindSource:
		var results []m.SourceResult
		results, evidence, err = conn.Sources(callCtx, ref, keys)
		for _, result := range results {
			answers = append(answers, sourceAnswer(result.Source, result.Evidence, result.Err))
		}
	default:
		err = fmt.Errorf("objects of kind %s are not read together", kind)
	}
	if err == nil && len(answers) != len(keys) {
		err = &m.Error{Kind: m.ErrInvalidRead, Message: fmt.Sprintf("%d results for %d objects", len(answers), len(keys))}
	}
	if err != nil {
		err = c.normalise(callCtx, err)
		answers = make([]adapterAnswer, len(keys))
		for i := range answers {
			answers[i] = adapterAnswer{read: payload{evidence: cloneReadEvidence(evidence)}, err: err}
		}
		return answers, err
	}
	for i := range answers {
		if answers[i].err != nil {
			answers[i].err = c.normalise(callCtx, answers[i].err)
		}
	}
	return answers, nil
}

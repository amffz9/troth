package query

import (
	"math/rand/v2"
	"strings"
	"testing"

	"troth/internal/sqltext"
)

// TestRandomTextsKeepNothingUnasked makes up texts from changes, transactions,
// conditions and loops, and plays each one many times as a server would, with
// other conditions every time. Whatever Troth would send must never change
// something while no transaction is open.
func TestRandomTextsKeepNothingUnasked(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	sent := 0
	for range 20_000 {
		program := randomBlock(random, 3, false)
		var text strings.Builder
		write(&text, program)
		uses := transactionsIn(sqltext.Batches(text.String())[0])
		if len(uses.late) > 0 {
			continue // refused
		}
		sent++
		for range 10 {
			played := &server{random: random, stepsLeft: 200}
			if uses.uncovered {
				played.open = 1 // the one that Troth opens
			}
			played.run(program)
			if played.keptUnasked {
				t.Fatalf("a change runs outside any transaction (Troth opens one: %v) in\n%s", uses.uncovered, text.String())
			}
		}
	}
	if sent < 5_000 {
		t.Errorf("only %d of 20000 texts would be sent: too much is refused", sent)
	}
}

// step is a statement; some have others inside.
type step struct {
	kind         string // change | read | begin | commit | rollback | block | if | while | try | return | break | continue
	inside, then []step // then: the ELSE of an IF, the CATCH of a TRY
}

func randomBlock(random *rand.Rand, depth int, inLoop bool) []step {
	kinds := []string{"change", "change", "read", "begin", "begin", "commit", "commit", "rollback"}
	if depth > 0 {
		kinds = append(kinds, "block", "if", "if", "while", "try", "return")
	}
	if inLoop {
		kinds = append(kinds, "break", "continue")
	}
	steps := make([]step, 1+random.IntN(4))
	for i := range steps {
		steps[i].kind = kinds[random.IntN(len(kinds))]
		switch steps[i].kind {
		case "block":
			steps[i].inside = randomBlock(random, depth-1, inLoop)
		case "while":
			steps[i].inside = randomBlock(random, depth-1, true)
		case "if":
			steps[i].inside = randomBlock(random, depth-1, inLoop)
			if random.IntN(2) == 0 {
				steps[i].then = randomBlock(random, depth-1, inLoop)
			}
		case "try":
			steps[i].inside, steps[i].then = randomBlock(random, depth-1, inLoop), randomBlock(random, depth-1, inLoop)
		}
	}
	return steps
}

func write(text *strings.Builder, steps []step) {
	// One statement after IF, ELSE or WHILE needs no BEGIN and END.
	body := func(steps []step) {
		if len(steps) == 1 && steps[0].kind != "if" {
			write(text, steps)
			return
		}
		text.WriteString("BEGIN\n")
		write(text, steps)
		text.WriteString("END\n")
	}
	for _, step := range steps {
		switch step.kind {
		case "change":
			text.WriteString("UPDATE T SET a = 1\n")
		case "read":
			text.WriteString("SELECT 1\n")
		case "begin":
			text.WriteString("BEGIN TRAN\n")
		case "commit":
			text.WriteString("COMMIT\n")
		case "rollback":
			text.WriteString("ROLLBACK\n")
		case "return", "break", "continue":
			text.WriteString(strings.ToUpper(step.kind) + "\n")
		case "block":
			text.WriteString("BEGIN\n")
			write(text, step.inside)
			text.WriteString("END\n")
		case "if":
			text.WriteString("IF @a = 1\n")
			body(step.inside)
			if step.then != nil {
				text.WriteString("ELSE\n")
				body(step.then)
			}
		case "while":
			text.WriteString("WHILE @a = 1\n")
			body(step.inside)
		case "try":
			text.WriteString("BEGIN TRY\n")
			write(text, step.inside)
			text.WriteString("END TRY\nBEGIN CATCH\n")
			write(text, step.then)
			text.WriteString("END CATCH\n")
		}
	}
}

// server plays a text. Conditions come out at random, and inside a TRY any
// statement can fail.
type server struct {
	random      *rand.Rand
	open        int
	tries       int
	stepsLeft   int
	keptUnasked bool
}

type outcome int

const (
	goesOn outcome = iota
	failed         // looks for a CATCH
	returned
	leftLoop
	nextRound
)

func (s *server) run(steps []step) outcome {
	for _, step := range steps {
		if s.stepsLeft--; s.stepsLeft < 0 {
			return returned
		}
		if s.tries > 0 && s.random.IntN(6) == 0 {
			return failed
		}
		if result := s.one(step); result != goesOn {
			return result
		}
	}
	return goesOn
}

func (s *server) one(step step) outcome {
	switch step.kind {
	case "change":
		s.keptUnasked = s.keptUnasked || s.open == 0
	case "begin":
		s.open++
	case "commit":
		s.open = max(0, s.open-1)
	case "rollback":
		s.open = 0
	case "return":
		return returned
	case "break":
		return leftLoop
	case "continue":
		return nextRound
	case "block":
		return s.run(step.inside)
	case "if":
		if s.random.IntN(2) == 0 {
			return s.run(step.inside)
		}
		return s.run(step.then)
	case "while":
		for s.random.IntN(3) > 0 {
			switch result := s.run(step.inside); result {
			case goesOn, nextRound:
			case leftLoop:
				return goesOn
			default:
				return result
			}
		}
	case "try":
		s.tries++
		result := s.run(step.inside)
		s.tries--
		if result == failed {
			return s.run(step.then)
		}
		return result
	}
	return goesOn
}

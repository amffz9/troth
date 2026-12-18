package mysql

import (
	"strings"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// stateOfError keeps the first error's SQLSTATE.
type stateOfError struct {
	recorder
	state string
}

func (s *stateOfError) Message(m model.QueryMessage) {
	if m.Error && s.state == "" {
		s.state = m.State
	}
	s.recorder.Message(m)
}

// A careful session is set read-only again before every batch, so a batch
// that switched it off (which the gate refuses, but the adapter does not
// rely on that) does not let the next one write (review B4). Errors carry
// their SQLSTATE.
func TestLiveQueryCarefulAgain(t *testing.T) {
	forEngines(t, func(t *testing.T, container *testkit.Container, mariaDB bool) {
		database := newDB(t, container)
		adminExec(t, admin(t, container, database), "CREATE TABLE q (a int)")
		careful := openQuery(t, openRoot(t, container), database, true)
		run(t, careful, "SET SESSION TRANSACTION READ WRITE")
		events := run(t, careful, "INSERT INTO q VALUES (1)")
		if len(events) == 0 || !strings.HasPrefix(events[0], "error 1792") {
			t.Errorf("the session wrote after its read-only setting was undone: %q", events)
		}
		heard := &stateOfError{}
		if err := careful.Run(withTimeout(t, 30*time.Second), "SELECT * FROM missing_table", heard); err != nil {
			t.Fatal(err)
		}
		if heard.state != "42S02" {
			t.Errorf("state %q, heard %q", heard.state, heard.all())
		}
	})
}

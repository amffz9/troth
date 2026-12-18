package postgres

import (
	"context"
	"sync"
	"testing"
	"time"

	"troth/internal/model"
)

// Parameters go by the extended protocol, numbered per statement; the
// careful session is set read-only again before each batch (review B4); and
// closing a session while a batch runs does not close the driver's
// connection twice (review S9).
func TestLiveQueryParametersCarefulAndClose(t *testing.T) {
	forVersions(t, func(t *testing.T, server *liveServer) {
		database := newDB(t, server)
		execAll(t, admin(t, server, database), `CREATE TABLE q (a integer, b text, c bytea)`)
		conn := openAs(t, server, "", "", Options{})

		session := openQuery(t, conn, database, model.QueryOptions{})
		runner, ok := session.(model.ParameterRunner)
		if !ok {
			t.Fatal("the session runs no parameters")
		}
		h := &heard{}
		err := runner.RunWith(withTimeout(t, time.Minute), model.QueryBatch{
			Text: "INSERT INTO q VALUES ($1, $2, $3); SELECT a, b, length(c) FROM q WHERE a = $1",
			Parameters: []model.QueryParameter{
				{Name: "1", Kind: model.ParamInteger, Text: "7"},
				{Name: "2", Kind: model.ParamNText, Text: "it's"},
				{Name: "3", Kind: model.ParamBytes, Text: "0102"},
			},
		}, h)
		if err != nil || !h.has("row 7|it's|2") {
			t.Errorf("parameters: %v %q", err, h.all())
		}

		careful := openQuery(t, conn, database, model.QueryOptions{Careful: true})
		run(t, careful, "SET default_transaction_read_only = off")
		if h := run(t, careful, "INSERT INTO q (a) VALUES (1)"); !h.has("error") {
			t.Errorf("the careful session wrote after its setting was undone: %q", h.all())
		}

		for range 5 {
			closing := openQuery(t, conn, database, model.QueryOptions{})
			var wait sync.WaitGroup
			wait.Add(1)
			go func() {
				defer wait.Done()
				_ = closing.Run(context.Background(), "SELECT pg_sleep(5)", &heard{})
			}()
			time.Sleep(200 * time.Millisecond)
			closing.Close()
			wait.Wait()
		}
	})
}

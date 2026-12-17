package mssql

import (
	"context"
	"database/sql"
	"regexp"
	"slices"
	"testing"
	"time"

	"troth/internal/model"
	"troth/internal/testkit"
)

// TestWhereTheTimeGoes records what reading 5,000 tables costs, part by part.
// It sets no limits: it is there to decide how a whole database is best read.
func TestWhereTheTimeGoes(t *testing.T) {
	needLive(t)
	for _, version := range versions {
		t.Run(version.tag, func(t *testing.T) {
			ctx := withTimeout(t, 15*time.Minute)
			container, err := testkit.Start(ctx, testkit.StartOptions{Image: version.image, Tag: "costs-" + version.tag})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { container.Remove(context.Background()) })
			if err := container.WaitReady(ctx, 3*time.Minute); err != nil {
				t.Fatal(err)
			}
			logEngineBuild(t, container)
			adminExec(t, admin(t, container, "master"), "CREATE DATABASE big")
			database := admin(t, container, "big")
			createManyTables(t, database)
			logPlainLists(t, database)
			logSectionCosts(t, container)
		})
	}
}

// onlyIDs matches the filter that limits a section to the requested objects.
var onlyIDs = regexp.MustCompile(`IN \(@ids\)`)

// logSectionCosts times every section of the detail read over all tables: in
// batches, as the core reads them, and as one statement for the whole database.
func logSectionCosts(t *testing.T, container *testkit.Container) {
	t.Helper()
	opened, err := New(Options{}).Open(withTimeout(t, time.Minute), profileFor("127.0.0.1", container.Port, "sa"), container.Password)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	adapterConn := opened.(*conn)
	listing, _ := readNames(t, opened, "big")
	var ids []int32
	for _, object := range listing.Objects {
		if object.Key.Class == model.ClassTable {
			id, err := objectIDs([]model.ObjectKey{object.Key})
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id...)
		}
	}
	err = adapterConn.withSession(withTimeout(t, 10*time.Minute), "big", func(ctx context.Context, session *sql.Conn) error {
		features, err := adapterConn.sessionFeatures(ctx, session)
		if err != nil {
			return err
		}
		inBatches := forObjects(model.MaxObjectsPerRead, detailSections)(features)
		var allBatches, allWhole time.Duration
		for i, whole := range detailSections(features) {
			batchRows, start := 0, time.Now()
			for batch := range slices.Chunk(ids, model.MaxObjectsPerRead) {
				sets, err := readAll(ctx, session, inBatches[i].sql, objectArguments(batch)...)
				if err != nil {
					return err
				}
				batchRows += len(sets[0].rows)
			}
			batches := time.Since(start)

			start = time.Now()
			text := onlyIDs.ReplaceAllString(whole.sql, "IN (SELECT object_id FROM sys.objects WHERE is_ms_shipped = 0)")
			sets, err := readAll(ctx, session, text)
			if err != nil {
				return err
			}
			once := time.Since(start)
			allBatches, allWhole = allBatches+batches, allWhole+once
			t.Logf("  %-14s in batches %8v (%6d rows), whole database %8v (%6d rows)",
				whole.name, batches.Round(time.Millisecond), batchRows, once.Round(time.Millisecond), len(sets[0].rows))
		}
		t.Logf("  %-14s in batches %8v, whole database %8v", "together", allBatches.Round(time.Millisecond), allWhole.Round(time.Millisecond))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// plainLists are the shortest statements that list a whole database for
// completion. Troth does not run them: they show what its own careful reads
// cost beyond the least a server has to do for the same names.
var plainLists = []struct{ what, statement string }{
	{"databases", `SELECT name FROM sys.databases`},
	{"schemas", `SELECT schema_id, name FROM sys.schemas`},
	{"tables and views", `SELECT object_id, schema_id, name, type FROM sys.objects WHERE type IN ('U', 'V')`},
	{"columns", `SELECT c.object_id, c.column_id, c.name, t.name, c.max_length, c.precision, c.scale, c.is_nullable
FROM sys.columns AS c
JOIN sys.objects AS o ON o.object_id = c.object_id AND o.type IN ('U', 'V')
JOIN sys.types AS t ON t.user_type_id = c.user_type_id`},
	{"indexes and their columns", `SELECT i.object_id, i.index_id, i.name, i.is_unique, i.is_primary_key, ic.key_ordinal, ic.column_id, ic.is_included_column
FROM sys.indexes AS i
JOIN sys.objects AS o ON o.object_id = i.object_id AND o.type IN ('U', 'V')
JOIN sys.index_columns AS ic ON ic.object_id = i.object_id AND ic.index_id = i.index_id`},
}

// logPlainLists records rows, elapsed time and the server's own processor time
// of each plain list, with the median of three runs.
func logPlainLists(t *testing.T, database *sql.DB) {
	t.Helper()
	ctx := withTimeout(t, 5*time.Minute)
	session, err := database.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	serverTime := func() time.Duration {
		var milliseconds int64
		if err := session.QueryRowContext(ctx, `SELECT cpu_time FROM sys.dm_exec_sessions WHERE session_id = @@SPID`).Scan(&milliseconds); err != nil {
			t.Fatal(err)
		}
		return time.Duration(milliseconds) * time.Millisecond
	}
	for _, list := range plainLists {
		var elapsed, processor []time.Duration
		count := 0
		for range 3 {
			before, start := serverTime(), time.Now()
			rows, err := session.QueryContext(ctx, list.statement)
			if err != nil {
				t.Fatalf("%s: %v", list.what, err)
			}
			count = 0
			for rows.Next() {
				count++
			}
			if err := rows.Err(); err != nil {
				t.Fatalf("%s: %v", list.what, err)
			}
			rows.Close()
			elapsed = append(elapsed, time.Since(start))
			processor = append(processor, serverTime()-before)
		}
		t.Logf("  plain list of %s: %d rows, %v %v, server processor time %v %v", list.what, count, median(elapsed), elapsed, median(processor), processor)
	}
}

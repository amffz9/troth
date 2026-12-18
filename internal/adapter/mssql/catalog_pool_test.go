package mssql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"testing"
	"time"
)

// Exercise database/sql's real pooling and cleanup without a server.
type poolConnector struct{ driver.Connector }
type poolConnection struct{ driver.Conn }

func (poolConnector) Connect(context.Context) (driver.Conn, error) { return &poolConnection{}, nil }
func (*poolConnection) Close() error                               { return nil }

func TestIdleCatalogConnectionsExpire(t *testing.T) {
	pool := sql.OpenDB(poolConnector{})
	defer pool.Close()
	options := Options{CatalogIdleTimeout: 100 * time.Millisecond}.withDefaults()
	options.configureCatalogPool(pool)
	checkout := func() *sql.Conn {
		session, err := pool.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	for range 3 {
		checkout().Close()
	}
	if stats := pool.Stats(); stats.Idle != 1 || stats.MaxIdleTimeClosed != 0 {
		t.Fatalf("expected one reusable session: %+v", stats)
	}
	waitForIdleCleanup(t, pool)
	checkout().Close()
	if pool.Stats().Idle != 1 {
		t.Fatal("an expired catalog should reopen on demand")
	}
}

func waitForIdleCleanup(t *testing.T, pool *sql.DB) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if stats := pool.Stats(); stats.OpenConnections == 0 && stats.MaxIdleTimeClosed > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("idle session was not released: %+v", pool.Stats())
}

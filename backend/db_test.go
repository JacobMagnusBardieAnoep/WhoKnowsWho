package main

import (
	"database/sql"
	"testing"
)

// Under load the app holds several connections at once. When those requests finish, the
// connections must stay open for the next requests instead of being closed and opened again.
func TestPoolKeepsIdleConnections(t *testing.T) {
	conn := newTestDB(t)
	configurePool(conn)

	held := make([]*sql.Conn, maxOpenConns)
	for i := range held {
		c, err := conn.Conn(t.Context())
		if err != nil {
			t.Fatalf("open connection %d: %v", i+1, err)
		}
		held[i] = c
	}
	for _, c := range held {
		if err := c.Close(); err != nil {
			t.Fatalf("release connection: %v", err)
		}
	}

	stats := conn.Stats()
	if stats.Idle != maxOpenConns || stats.MaxIdleClosed != 0 {
		t.Errorf("after releasing %d connections: %d idle and %d closed, want %d idle and 0 closed",
			maxOpenConns, stats.Idle, stats.MaxIdleClosed, maxOpenConns)
	}
}

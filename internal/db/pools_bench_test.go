package db

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
)

// BenchmarkOpenScratchLoad models league_load.go building a native league inside a scratch DB.
func BenchmarkOpenScratchLoad(b *testing.B) {
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		pools, err := OpenScratch(ctx)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := pools.Write().ExecContext(ctx, `CREATE TABLE events (seq INTEGER PRIMARY KEY, body TEXT NOT NULL)`); err != nil {
			_ = pools.Close()
			b.Fatal(err)
		}
		for i := range 200 {
			if _, err := pools.ExecWrite(ctx, func(tx *sql.Tx) (sql.Result, error) {
				return tx.ExecContext(ctx, `INSERT INTO events(seq, body) VALUES (?, ?)`, i, fmt.Sprintf(`{"seq":%d,"kind":"lineup"}`, i))
			}); err != nil {
				_ = pools.Close()
				b.Fatal(err)
			}
		}
		var count int
		if err := pools.Read().QueryRowContext(ctx, `SELECT count(*) FROM events`).Scan(&count); err != nil || count != 200 {
			_ = pools.Close()
			b.Fatalf("scratch read count = %d, err = %v", count, err)
		}
		b.StopTimer()
		if err := pools.Close(); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}

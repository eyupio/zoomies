package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// BenchmarkKennelQueued is the count of one repository's waiting jobs, against
// a growing history of its finished ones. What it costs has to follow the
// queue, not the history.
func BenchmarkKennelQueued(b *testing.B) {
	for _, jobs := range []int{2_000, 20_000} {
		b.Run(fmt.Sprintf("jobs=%d", jobs), func(b *testing.B) {
			now := time.Now().UTC()
			s := newTestStoreAt(b, func() time.Time { return now })
			ctx := context.Background()
			pageHistory(b, s, now, jobs)
			if _, err := s.exec(ctx, `UPDATE jobs SET repo = 'acme/api'`); err != nil {
				b.Fatal(err)
			}
			var want int
			if err := s.read.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs NOT INDEXED
				WHERE repo = 'acme/api' AND state = 'queued' AND matched = 1`).Scan(&want); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				var got int
				if err := s.read.QueryRowContext(ctx, kennelQueuedSQL, "acme/api", string(JobQueued)).Scan(&got); err != nil || got != want {
					b.Fatalf("counted %d queued jobs, want %d (%v)", got, want, err)
				}
			}
		})
	}
}

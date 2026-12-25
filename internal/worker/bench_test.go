package worker

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/voduybaokhanh/go-ledger-worker/internal/store"
	"github.com/voduybaokhanh/go-ledger-worker/internal/testdb"
)

// BenchmarkWorkerThroughput measures jobs/second of the whole claim -> handler -> finalize DONE loop on
// real Postgres, with a zero-latency SimulatedHandler (measures infrastructure cost, not the handler).
// Each iteration seeds 5000 rows then runs until drained; the result is in the "jobs/s" metric.
//
// Run (needs TEST_DATABASE_URL):
//
//	go test ./internal/worker -run '^$' -bench WorkerThroughput -benchtime 3x
func BenchmarkWorkerThroughput(b *testing.B) {
	const jobs = 5000
	for _, conc := range []int{1, 4, 16} {
		b.Run(fmt.Sprintf("concurrency=%d", conc), func(b *testing.B) {
			var spent time.Duration
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				s := testdb.New(b)
				testdb.SeedOutbox(b, s, jobs)
				w, err := New(store.NewOutboxRepo(s.Pool()), SimulatedHandler{}, Config{
					Concurrency: conc, MaxAttempts: 3, PollInterval: 5 * time.Millisecond, Lease: time.Minute,
				}, quiet)
				if err != nil {
					b.Fatal(err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan error, 1)
				b.StartTimer()

				start := time.Now()
				go func() { done <- w.Run(ctx) }()
				waitAllDone(b, s, jobs)
				spent += time.Since(start)

				b.StopTimer()
				cancel()
				if err := <-done; err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(jobs*b.N)/spent.Seconds(), "jobs/s")
		})
	}
}

func waitAllDone(b *testing.B, s *store.Store, want int) {
	b.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		var n int
		if err := s.Pool().QueryRow(context.Background(), `SELECT count(*) FROM outbox WHERE status = 'DONE'`).Scan(&n); err != nil {
			b.Fatal(err)
		}
		if n == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	b.Fatal("timed out waiting for the benchmark to drain the outbox")
}

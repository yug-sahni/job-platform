package worker

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/yug-sahni/job-platform/internal/jobs"
	"github.com/yug-sahni/job-platform/internal/testdb"
)

func TestManyWorkersNeverShareAJob(t *testing.T) {
	const jobCount = 1000
	const workerCount = 5

	ctx := context.Background()
	db := testdb.New(t)
	store := jobs.NewStore(db)
	dataDir := t.TempDir()

	err := os.WriteFile(filepath.Join(dataDir, "input.csv"), []byte("amount\n1\n2\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	for range jobCount {
		if _, err := store.Create(ctx, "csv_summary", jobs.Payload{File: "input.csv"}); err != nil {
			t.Fatal(err)
		}
	}

	// Start 5 workers at the same time. Each one stops when the queue is empty.
	var wg sync.WaitGroup
	for range workerCount {
		wg.Go(func() {
			w := &Worker{
				Jobs:    store,
				DataDir: dataDir,
				Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			}
			for {
				worked, err := w.RunOne(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				if !worked {
					return
				}
			}
		})
	}
	wg.Wait()

	var succeeded, takenTwice int
	err = db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'succeeded'),
		       count(*) FILTER (WHERE attempts > 1)
		FROM jobs`).Scan(&succeeded, &takenTwice)
	if err != nil {
		t.Fatal(err)
	}
	if succeeded != jobCount {
		t.Errorf("%d jobs succeeded, want %d", succeeded, jobCount)
	}
	if takenTwice != 0 {
		t.Errorf("%d jobs were taken more than once, want 0", takenTwice)
	}
}

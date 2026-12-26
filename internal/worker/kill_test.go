package worker

import (
	"context"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yug-sahni/job-platform/internal/jobs"
	"github.com/yug-sahni/job-platform/internal/testdb"
)

// This test starts real worker programs and kills them at random while they work.
func TestKilledWorkersLoseNoJobs(t *testing.T) {
	const jobCount = 500
	const workerCount = 5

	ctx := context.Background()
	db := testdb.New(t)
	store := jobs.NewStore(db)
	dir := t.TempDir()

	// A file with many rows, so that workers are often killed in the middle of a job.
	csvText := "city,amount\n" + strings.Repeat("Delhi,10\n", 200_000)
	if err := os.WriteFile(filepath.Join(dir, "input.csv"), []byte(csvText), 0o600); err != nil {
		t.Fatal(err)
	}
	for range jobCount {
		if _, err := store.Create(ctx, "csv_summary", jobs.Payload{File: "input.csv"}); err != nil {
			t.Fatal(err)
		}
	}

	program := filepath.Join(dir, "worker.exe")
	build := exec.Command("go", "build", "-o", program, "../../cmd/worker")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build worker: %v\n%s", err, output)
	}

	start := func() *exec.Cmd {
		cmd := exec.Command(program)
		cmd.Env = append(os.Environ(),
			"DATABASE_URL="+db.Config().ConnString(), "DATA_DIR="+dir, "LEASE=1s", "KEEP_FILES=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return cmd
	}
	kill := func(cmd *exec.Cmd) {
		cmd.Process.Kill()
		cmd.Wait()
	}

	workers := make([]*exec.Cmd, workerCount)
	for i := range workers {
		workers[i] = start()
	}
	defer func() {
		for _, cmd := range workers {
			kill(cmd)
		}
	}()

	// Every 200 ms, kill a random worker and start a new one in its place.
	kills := 0
	deadline := time.Now().Add(2 * time.Minute)
	for {
		var unfinished int
		err := db.QueryRow(ctx, `
			SELECT count(*) FROM jobs WHERE status IN ('queued', 'running')`).Scan(&unfinished)
		if err != nil {
			t.Fatal(err)
		}
		if unfinished == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d jobs are stuck", unfinished)
		}

		i := rand.IntN(workerCount)
		kill(workers[i])
		workers[i] = start()
		kills++
		time.Sleep(200 * time.Millisecond)
	}

	var succeeded, rescued int
	err := db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'succeeded'),
		       count(*) FILTER (WHERE attempts > 1)
		FROM jobs`).Scan(&succeeded, &rescued)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("killed %d workers, rescued %d jobs", kills, rescued)

	if succeeded != jobCount {
		t.Errorf("%d jobs succeeded, want %d", succeeded, jobCount)
	}
	if rescued == 0 {
		t.Error("no worker was killed in the middle of a job, so this proved nothing")
	}
}

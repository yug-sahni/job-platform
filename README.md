# Distributed Job Execution Platform

[![CI](https://github.com/yug-sahni/job-platform/actions/workflows/ci.yml/badge.svg)](https://github.com/yug-sahni/job-platform/actions/workflows/ci.yml)

Some work is too slow to do inside a web request, such as processing a large CSV file. This platform accepts the job, replies at once with an ID, and does the work in the background. The client uses the ID to check progress and get the result.

The jobs themselves are simple on purpose. The aim of the project is to stay correct when things go wrong, and to prove it with tests.

**Built with:** Go, PostgreSQL, Docker Compose, Prometheus, Grafana, k6 and GitHub Actions.

## How it works

```mermaid
flowchart LR
    client[Client] -->|sends a CSV file| api[API]
    api -->|saves the job| db[(PostgreSQL)]
    api -->|saves the file| files[(Shared folder)]
    workers[Workers] -->|claim jobs, save results| db
    workers -->|read the file| files
    prometheus[Prometheus] -->|collects metrics| api
    prometheus -->|collects metrics| workers
    grafana[Grafana] --> prometheus
```

PostgreSQL stores every job and is also the queue. Workers are separate processes, and any number of them can run at the same time.

```mermaid
stateDiagram-v2
    [*] --> queued
    queued --> running: a worker claims it
    running --> succeeded
    running --> failed: bad input, or no attempts left
    running --> queued: retry, or the worker died
```

## Problems it solves

| Problem | Solution | Proof |
|---|---|---|
| Two workers take the same job | Row locks with `FOR UPDATE SKIP LOCKED` | 1,000 jobs and 5 workers, no job taken twice. CI runs this test 20 times in a row |
| A job fails for a moment | Up to 5 attempts, with growing and slightly random delays | Tests for errors, timeouts and panics |
| A worker dies in the middle of a job | The worker owns a job for 15 seconds and keeps renewing it. If it stops, another worker takes over | Workers are killed at random while 500 jobs run. Every job still succeeds |
| A slow worker comes back after losing its job | Its result is refused, because the job has a newer attempt number | Lease tests |
| A client sends the same request twice | Idempotency keys | 20 requests at the same time create one job |
| It is hard to see what is happening | JSON logs, metrics and a dashboard | Load test with 1, 3 and 5 workers |

## Try it

You need [Docker](https://docs.docker.com/get-docker/). On Windows PowerShell, write `curl.exe` instead of `curl`.

```sh
git clone https://github.com/yug-sahni/job-platform.git
cd job-platform
docker compose up -d --build
```

Send a job:

```sh
curl -F "type=csv_summary" -F "file=@samples/sales.csv" http://localhost:8080/jobs
```

The reply has the job's `id`. Use it to get the result:

```sh
curl http://localhost:8080/jobs/1
```

The dashboard is at <http://localhost:3000/d/job-platform>.

To stop everything, run `docker compose down`. Add `-v` to delete the saved jobs and files too.

## API

| Request | What it does |
|---|---|
| `POST /jobs` | Adds a job. Send a form with `type` and `file` (up to 50 MB) |
| `GET /jobs/{id}` | Shows the status and the result |
| `GET /jobs/{id}/file` | Downloads the cleaned file of a `csv_clean` job |
| `GET /health` | Checks that the API can reach the database |
| `GET /metrics` | Metrics for Prometheus |

There are three job types:

| Type | What it does | Extra fields |
|---|---|---|
| `csv_summary` | Counts rows and empty cells, and gives the smallest, largest and average value of number columns | none |
| `csv_report` | Groups the rows by one column and adds up another | `group_by`, `sum_of` |
| `csv_clean` | Trims spaces, and removes empty and repeated rows | none |

To make it safe to send a request twice, add an `Idempotency-Key` header:

```sh
curl -H "Idempotency-Key: order-42" -F "type=csv_report" -F "group_by=city" -F "sum_of=amount" -F "file=@samples/sales.csv" http://localhost:8080/jobs
```

| Request | Reply |
|---|---|
| New key | `202` with a new job |
| Same key, same request | `200` with the first job |
| Same key, different request | `422` |

## Load test

50 clients send 500 `csv_summary` jobs. Each file has 300,000 rows (1.2 MB). Everything runs on one Windows PC with Docker Desktop, including the clients and the database.

```mermaid
xychart-beta
    title "Jobs finished per second"
    x-axis ["1 worker", "3 workers", "5 workers"]
    y-axis "Jobs per second" 0 --> 140
    bar [34.9, 87.6, 118.1]
```

| Workers | Jobs per second | Speed-up | Median time per job | 95% of jobs finished within |
|---|---|---|---|---|
| 1 | 34.9 | 1.0x | 1.33 s | 1.53 s |
| 3 | 87.6 | 2.5x | 0.52 s | 0.63 s |
| 5 | 118.1 | 3.4x | 0.42 s | 0.53 s |

The time per job includes the wait in the queue. All 1,500 jobs succeeded. These numbers come from one run for each number of workers, so expect them to change a little each time.

Five workers are not five times as fast. The likely reason is that the workers, the API, the database and the clients all share one computer.

### What the load test found

In the first load test, 3 workers were no faster than 1 (26.6 and 26.5 jobs per second). No job had failed or been retried. But for about 12 seconds, jobs that normally took 0.03 seconds took 1 to 4 seconds.

This happened after about 450 MB of uploads, which pointed to the disk. The platform never deleted uploaded files, so I changed the worker to delete each file as soon as its job is finished. In the next load test the pause was gone, and 3 workers were 2.5 times as fast as 1.

### Run it yourself

```sh
docker compose up -d --scale worker=5
docker compose run --rm loadtest
```

## Tests

The tests need Go and the database from Docker Compose. Each test uses its own temporary data.

```sh
# Linux and macOS
export TEST_DATABASE_URL="postgres://jobs:jobs@localhost:15432/jobs?sslmode=disable"

# Windows PowerShell
$env:TEST_DATABASE_URL = "postgres://jobs:jobs@localhost:15432/jobs?sslmode=disable"

go test ./...
```

## What it guarantees, and its limits

- **A job can run more than once.** If a worker finishes the work but dies before saving the result, the job runs again. This is called at-least-once delivery, so every job type must be safe to repeat.
- **PostgreSQL is the queue on purpose.** It is enough at this size, and there is one system less to run and explain. A much larger system might need a separate queue such as Kafka.
- **All workers share one folder for files.** To run on several computers, the files would have to move to shared storage such as S3.
- **Some files are never deleted.** This includes the results of `csv_clean` jobs, and the upload of a job whose worker died at the wrong moment.
- **There is no login.** The API, the database and the dashboard only listen on your own computer, and the database password is only for local use.

## Folders

| Folder | What is in it |
|---|---|
| `cmd` | The three programs: `api`, `worker` and `migrate` |
| `internal/jobs` | The queue: all SQL for claiming, retrying and recovering jobs |
| `internal/worker` | The worker loop, and the tests that kill workers |
| `internal/csvjobs` | The three job types |
| `internal/metrics` | The metrics |
| `migrations` | The database tables |
| `deploy` | Settings for Prometheus and Grafana |
| `loadtest` | The k6 load test |

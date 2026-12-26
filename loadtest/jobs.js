// Sends 500 jobs and waits for each one to finish.
import http from 'k6/http';
import { check, sleep } from 'k6';
import { Trend } from 'k6/metrics';

const api = __ENV.API_URL;
const jobSeconds = new Trend('job_seconds'); // from sending a job until it is finished

// 300,000 short rows, so that one job takes real work.
const csv = 'a,b\n' + '1,2\n'.repeat(300000);

export const options = {
  scenarios: {
    jobs: {
      executor: 'shared-iterations',
      vus: 50, // 50 clients at the same time
      iterations: 500,
      maxDuration: '10m',
    },
  },
  thresholds: {
    checks: ['rate==1'], // every job must succeed
  },
};

export default function () {
  const start = Date.now();
  const sent = http.post(`${api}/jobs`, {
    type: 'csv_summary',
    file: http.file(csv, 'load.csv', 'text/csv'),
  });
  if (!check(sent, { 'job accepted': (r) => r.status === 202 })) {
    return;
  }

  const id = sent.json('id');
  let status = 'queued';
  while (status === 'queued' || status === 'running') {
    sleep(0.1);
    status = http.get(`${api}/jobs/${id}`, { tags: { name: 'get job' } }).json('status');
  }
  check(status, { 'job succeeded': (s) => s === 'succeeded' });
  jobSeconds.add((Date.now() - start) / 1000);
}
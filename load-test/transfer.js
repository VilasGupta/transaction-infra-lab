import http from 'k6/http';
import { check, sleep } from 'k6';
import { uuidv4 } from 'https://jslib.k6.io/k6-utils/1.4.0/index.js';

export const options = {
  vus: 10,
  duration: '30s',
  thresholds: {
    // fail the test if p99 latency exceeds 500ms
    http_req_duration: ['p(99)<500'],
    // fail the test if more than 1% of requests fail
    http_req_failed: ['rate<0.01'],
  },
};

const BASE_URL = 'http://localhost:3000';
const HEADERS = { 'Content-Type': 'application/json' };

// setup() runs once before the load test starts.
export function setup() {
  return { fromID: 1, toID: 2 };
}

// default() runs once per virtual user per iteration for the test duration.
export default function (data) {
  const transferID = uuidv4();
  const res = http.post(
    `${BASE_URL}/api/v1/transfer`,
    JSON.stringify({
      from_account_id: data.fromID,
      to_account_id: data.toID,
      amount: '1.00',
      transfer_id: transferID,
    }),
    { headers: { ...HEADERS, 'Idempotency-Key': transferID } }
  );

  check(res, {
    'status is 200': (r) => r.status === 200,
    'response has transactions': (r) => JSON.parse(r.body).length === 2,
  });

  sleep(0.1);
}

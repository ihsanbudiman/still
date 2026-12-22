import { expect, test } from '@playwright/test';

test('process, schema readiness and API version respond on the app origin', async ({ request }) => {
  for (const path of ['/healthz', '/readyz', '/api/v1/version']) {
    const response = await request.get(path);
    expect(response.status(), path).toBe(200);
    expect(response.headers()['content-type'], path).not.toContain('text/html');
  }
  const version = await request.get('/api/v1/version');
  expect(version.headers()['content-type']).toContain('application/json');
  expect(await version.json()).toEqual(expect.objectContaining({ version: expect.any(String) }));
});

test('deep links serve the application, missing assets and APIs return a real 404', async ({
  request
}) => {
  for (const path of [
    '/',
    '/p/WR',
    '/p/WR/board',
    '/p/WR/issues',
    '/issue/WR-43',
    '/p/WR/burndown?unit=points'
  ]) {
    const response = await request.get(path, { headers: { accept: 'text/html' } });
    expect(response.status(), path).toBe(200);
    expect(response.headers()['content-type'], path).toContain('text/html');
    const policy = response.headers()['content-security-policy'];
    expect(policy, path).toContain("default-src 'none'");
    expect(policy, path).toContain("frame-ancestors 'none'");
    expect(policy, path).toContain("base-uri 'none'");
    const scriptPolicy = policy.split(';').find((rule) => rule.trim().startsWith('script-src'));
    expect(scriptPolicy, path).toContain("'sha256-");
    expect(scriptPolicy, path).not.toContain("'unsafe-inline'");
    expect(scriptPolicy, path).not.toContain("'unsafe-eval'");
    expect(response.headers()['x-content-type-options'], path).toBe('nosniff');
  }
  for (const path of [
    '/api/unknown',
    '/api/v1/not-a-route',
    '/_app/missing.js',
    '/missing.css',
    '/images/missing.svg'
  ]) {
    const response = await request.get(path, { headers: { accept: 'text/html' } });
    expect(response.status(), path).toBe(404);
    expect(response.headers()['content-type'], path).not.toContain('text/html');
    if (path.startsWith('/api/')) {
      expect(await response.json()).toMatchObject({
        code: expect.any(String),
        message: expect.any(String)
      });
    }
  }
});

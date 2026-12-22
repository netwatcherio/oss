// Logs in once via the controller API and stores the session the way the
// panel does (localStorage "netwatcher.session" = {token, user}), so specs
// start authenticated without going through the login form each time.
import fs from 'node:fs';
import path from 'node:path';
import { request } from '@playwright/test';
import { env, hasCredentials, storageStatePath, SESSION_KEY, missingCredentialsMessage } from './env';

export default async function globalSetup() {
  fs.mkdirSync(path.dirname(storageStatePath), { recursive: true });
  const origin = new URL(env.baseURL).origin;

  if (!hasCredentials) {
    console.warn(`[e2e] ${missingCredentialsMessage}`);
    fs.writeFileSync(storageStatePath, JSON.stringify({ cookies: [], origins: [] }));
    return;
  }

  const api = await request.newContext({ baseURL: env.apiURL });
  const res = await api.post('/auth/login', { data: { email: env.email, password: env.password } });
  if (!res.ok()) {
    throw new Error(`[e2e] Login as ${env.email} failed: ${res.status()} ${await res.text()}`);
  }
  const body = await res.json();
  await api.dispose();

  const session = { token: body.token, user: body.data };
  fs.writeFileSync(
    storageStatePath,
    JSON.stringify({
      cookies: [],
      origins: [{ origin, localStorage: [{ name: SESSION_KEY, value: JSON.stringify(session) }] }],
    }),
  );
}

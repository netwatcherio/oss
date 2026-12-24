// Environment for the e2e suite. Credentials are never committed: export them
// in your shell (see e2e/README.md). When they're missing the whole suite skips.
import path from 'node:path';

export const env = {
  baseURL: process.env.E2E_BASE_URL || 'http://localhost:3000',
  apiURL: (process.env.E2E_API_URL || 'http://localhost:8080').replace(/\/$/, ''),
  email: process.env.E2E_EMAIL || '',
  password: process.env.E2E_PASSWORD || '',
  /** Seeded fixture IDs (docs/development.md). Override if your dev DB differs. */
  workspaceId: Number(process.env.E2E_WORKSPACE_ID || 1),
  workspaceName: process.env.E2E_WORKSPACE_NAME || 'Dev Workspace',
  onlineAgentId: Number(process.env.E2E_AGENT_ID || 1),
  uninitializedAgentId: Number(process.env.E2E_UNINITIALIZED_AGENT_ID || 2),
  pingProbeId: Number(process.env.E2E_PING_PROBE_ID || 1),
  dnsProbeId: Number(process.env.E2E_DNS_PROBE_ID || 6),
  httpProbeId: Number(process.env.E2E_HTTP_PROBE_ID || 8),
  pingProbeTarget: process.env.E2E_PING_PROBE_TARGET || '1.1.1.1',
};

export const hasCredentials = Boolean(env.email && env.password);
export const missingCredentialsMessage =
  'E2E_EMAIL / E2E_PASSWORD not set — skipping e2e suite (see panel/e2e/README.md)';

export const storageStatePath = path.join(__dirname, '.auth', 'user.json');
export const SESSION_KEY = 'netwatcher.session';

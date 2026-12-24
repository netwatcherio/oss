import { describe, expect, it } from 'vitest';
import type { ProbeData } from '@/types';
import { describeProbe, formatMs, formatPct, summarize, targetTitle, toServiceChecks } from './serviceResults';

const row = (payload: any, at = '2026-01-01T00:00:00Z') => ({ created_at: at, agent_id: 1, payload } as ProbeData);
const one = (type: string, payload: any, metadata: any = {}) => toServiceChecks([row(payload)], { type, metadata })[0]!;

describe('targetTitle', () => {
  it.each([
    ['https://example.com', 'example.com'],
    ['https://example.com/', 'example.com'],
    ['http://example.com:8080/health', 'example.com:8080/health'],
    ['example.com:443', 'example.com'],
    ['1.1.1.1', '1.1.1.1'],
    ['2001:db8::1', '2001:db8::1'],
    ['[2001:db8::1]:443', '2001:db8::1'],
  ])('%s → %s', (raw, want) => expect(targetTitle(raw)).toBe(want));
});

describe('toServiceChecks', () => {
  it('sorts newest first', () => {
    const got = toServiceChecks([row({}, '2026-01-01T00:00:00Z'), row({}, '2026-01-02T00:00:00Z')], { type: 'DNS', metadata: {} });
    expect(got.map(c => c.at)).toEqual(['2026-01-02T00:00:00Z', '2026-01-01T00:00:00Z']);
  });

  it('reads DNS results', () => {
    const ok = one('DNS', { response_code: 'NOERROR', query_time_ms: 4.2, answers: [{ type: 'A', value: '1.2.3.4', ttl: 60 }] });
    expect(ok).toMatchObject({ verdict: 'ok', label: 'NOERROR', detail: '1.2.3.4', ms: 4.2 });
    expect(one('DNS', { response_code: 'NXDOMAIN', answers: null }).verdict).toBe('warn');
    expect(one('DNS', { response_code: 'SERVFAIL' }).verdict).toBe('fail');
    expect(one('DNS', { error: 'timeout', query_time_ms: 0 })).toMatchObject({ verdict: 'fail', label: 'Failed', detail: 'timeout', ms: null });
  });

  it('reads HTTP results', () => {
    expect(one('HTTP', { status_code: 200, status_text: '200 OK', total_ms: 80 })).toMatchObject({ verdict: 'ok', label: '200 OK', ms: 80 });
    expect(one('HTTP', { status_code: 404, status_text: '404 Not Found' }).verdict).toBe('fail');
    expect(one('HTTP', { error: 'refused', status_code: 0 })).toMatchObject({ verdict: 'fail', label: 'Failed', detail: 'refused' });
  });

  it('judges HTTP against what the probe was set to expect', () => {
    expect(one('HTTP', { status_code: 401 }, { expected_status: [401] }).verdict).toBe('ok');
    expect(one('HTTP', { status_code: 204 }, { expected_status: [200] })).toMatchObject({ verdict: 'warn', detail: 'Expected status 200' });
    expect(one('HTTP', { status_code: 200, content_match: false }, { expected_content: 'hello' }).verdict).toBe('fail');
    // Without expected text the agent always reports false.
    expect(one('HTTP', { status_code: 200, content_match: false }).verdict).toBe('ok');
  });

  it('reads TLS results', () => {
    const t = { start_timestamp: '2026-01-01T00:00:00.000Z', stop_timestamp: '2026-01-01T00:00:00.040Z' };
    expect(one('TLS', { ...t, days_until_expiry: 41, issuer_org: 'CA' })).toMatchObject({ verdict: 'ok', label: '41 days left', ms: 40 });
    expect(one('TLS', { ...t, days_until_expiry: 5, is_expiring_soon: true }).verdict).toBe('warn');
    expect(one('TLS', { ...t, days_until_expiry: -2, is_expired: true })).toMatchObject({ verdict: 'fail', label: 'Expired' });
    expect(one('TLS', { ...t, error: 'tls dial failed' })).toMatchObject({ verdict: 'fail', label: 'Failed', ms: null });
  });

  it('reads SNMP results', () => {
    const sys = { oid: '.1.3.6.1.2.1.1.5.0', value: 'switch-1', type: 'string', name: '.0' };
    const none = { oid: '.1.3.6.1.9.9.0', value: '<nil>', type: 'unknown', name: '.0' };
    expect(one('SNMP', { query_time_ms: 12.5, results: [sys, none] }))
      .toMatchObject({ verdict: 'ok', label: '1 value', detail: 'System name: switch-1 · 1 not available', ms: 12.5 });
    expect(one('SNMP', { query_time_ms: 5, results: [none] })).toMatchObject({ verdict: 'warn', label: 'No values' });
    // A timeout's 20 s is not a response time.
    expect(one('SNMP', { query_time_ms: 20000, results: [], error: 'get failed: request timeout' }))
      .toMatchObject({ verdict: 'fail', label: 'Failed', detail: 'get failed: request timeout', ms: null });
  });

  it('puts the long SNMP device description last', () => {
    const results = [
      { oid: '.1.3.6.1.2.1.1.1.0', value: 'long text', type: 'string' },
      { oid: '.1.3.6.1.2.1.1.5.0', value: 'switch-1', type: 'string' },
    ];
    expect(one('SNMP', { results }).detail).toBe('System name: switch-1 · Description: long text');
  });

  it('describes SNMP probes without their secrets', () => {
    const p = { type: 'SNMP', targets: [{ target: '192.0.2.1' }], metadata: { version: '2c', profile: 'custom', community: 'secret' } } as any;
    expect(describeProbe(p)).toBe('192.0.2.1 · SNMP v2c · custom OIDs');
    expect(describeProbe({ ...p, metadata: {} })).toBe('192.0.2.1 · SNMP');
  });

  it('copes with a missing payload', () => {
    for (const type of ['DNS', 'HTTP', 'TLS', 'SNMP']) expect(() => one(type, null)).not.toThrow();
  });
});

describe('summarize', () => {
  it('leaves failed checks out of the times', () => {
    const checks = toServiceChecks([
      row({ status_code: 200, total_ms: 10 }), row({ status_code: 200, total_ms: 30 }), row({ error: 'x', total_ms: 9000 }),
    ], { type: 'HTTP', metadata: {} });
    expect(summarize(checks)).toMatchObject({ total: 3, failed: 1, avgMs: 20, p95Ms: 30 });
  });
  it('has no numbers without checks', () => {
    expect(summarize([])).toEqual({ total: 0, failed: 0, successPct: null, avgMs: null, p95Ms: null });
  });
});

it('never shows 100% when something failed', () => {
  expect(formatPct(99.98)).toBe('99.9%');
  expect(formatPct(100)).toBe('100%');
  expect(formatMs(null)).toBe('–');
});

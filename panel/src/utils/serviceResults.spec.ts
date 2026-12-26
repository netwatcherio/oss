import { describe, expect, it } from 'vitest';
import type { ProbeData } from '@/types';
import { describeProbe, formatMs, formatPct, summarize, summarizeService, targetTitle, toServiceChecks } from './serviceResults';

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

describe('summarizeService', () => {
    it('words SNMP results as a device answering, not as a status', () => {
        const check = (verdict: 'ok' | 'warn' | 'fail', label: string) => ({ verdict, label, detail: '', ms: 12 } as any);
        expect(summarizeService('SNMP', 'switch-1', [check('ok', '3 values')]).headline).toBe('switch-1 is answering SNMP queries');
        expect(summarizeService('SNMP', 'switch-1', [check('warn', 'No values')])).toMatchObject({ status: 'degraded', headline: 'switch-1 answered, but returned none of the requested values' });
        expect(summarizeService('SNMP', 'switch-1', [check('fail', 'Failed')])).toMatchObject({ status: 'critical', headline: 'switch-1 is not answering SNMP queries' });
    });
  const at = (i: number) => new Date(Date.UTC(2026, 0, 1, 0, 60 - i)).toISOString();
  // payloads[0] is the newest check
  const checks = (type: string, payloads: any[], metadata: any = {}) =>
    toServiceChecks(payloads.map((p, i) => row(p, at(i))), { type, metadata });
  const dnsOk = { response_code: 'NOERROR', query_time_ms: 20, answers: [{ type: 'A', value: '1.2.3.4', ttl: 60 }] };
  const httpOk = { status_code: 200, status_text: '200 OK', total_ms: 80 };

  it('no checks is unknown, not healthy', () => {
    expect(summarizeService('DNS', 'example.com', []).status).toBe('unknown');
  });

  it('healthy DNS says what it resolved to and how fast', () => {
    const v = summarizeService('DNS', 'example.com', checks('DNS', [dnsOk, dnsOk, dnsOk]));
    expect(v.status).toBe('healthy');
    expect(v.headline).toBe('example.com resolves normally');
    expect(v.detail).toContain('NOERROR (1.2.3.4)');
    expect(v.detail).toContain('All 3 lookups in this period succeeded');
    expect(v.detail).toContain('20.0 ms on average');
  });

  it('a failing latest check is critical and gives the reason', () => {
    const v = summarizeService('HTTP', 'example.com', checks('HTTP', [{ error: 'connection refused' }, httpOk]));
    expect(v.status).toBe('critical');
    expect(v.headline).toBe('example.com is not responding correctly');
    expect(v.detail).toContain('connection refused');
    expect(v.detail).toContain('1 of 2 checks in this period failed');
  });

  it('working now but under 95% success is degraded', () => {
    const v = summarizeService('HTTP', 'example.com', checks('HTTP', [httpOk, { error: 'timeout' }, httpOk, httpOk]));
    expect(v.status).toBe('degraded');
    expect(v.headline).toContain('unreliable');
    expect(v.detail).toContain('1 of 4 checks');
  });

  it('a rare past failure stays healthy but is still mentioned', () => {
    const many = [httpOk, { error: 'timeout' }, ...Array.from({ length: 28 }, () => httpOk)];
    const v = summarizeService('HTTP', 'example.com', checks('HTTP', many));
    expect(v.status).toBe('healthy');
    expect(v.detail).toContain('1 of 30 checks in this period failed (96.7% succeeded)');
  });

  it('NXDOMAIN is explained rather than called a failure', () => {
    const v = summarizeService('DNS', 'nope.example', checks('DNS', [{ response_code: 'NXDOMAIN' }]));
    expect(v.status).toBe('degraded');
    expect(v.headline).toBe('The resolver says nope.example does not exist');
  });

  it('TLS: valid, expiring and expired', () => {
    const t = (p: any) => summarizeService('TLS', 'example.com', checks('TLS', [{ start_timestamp: at(0), stop_timestamp: at(0), issuer_org: 'Example CA', ...p }]));
    const ok = t({ days_until_expiry: 41 });
    expect(ok.status).toBe('healthy');
    expect(ok.headline).toBe('The certificate for example.com is valid');
    expect(ok.detail).toContain('41 days left, issued by Example CA');
    const soon = t({ days_until_expiry: 5, is_expiring_soon: true });
    expect(soon.status).toBe('degraded');
    expect(soon.headline).toBe('The certificate for example.com expires soon');
    const gone = t({ days_until_expiry: -2, is_expired: true });
    expect(gone.status).toBe('critical');
    expect(gone.headline).toBe('The certificate for example.com has expired');
  });
});

// Turns raw DNS, HTTP, TLS and SNMP probe rows into what the probe pages show.
import type { Probe, ProbeData } from '@/types';
import { SYS_DESCR, toSnmpValue, type SnmpValue } from '@/utils/snmpValues';

export const SERVICE_TYPES = ['DNS', 'HTTP', 'TLS', 'SNMP'] as const;
export type ServiceType = (typeof SERVICE_TYPES)[number];

export function isServiceType(type: string | undefined): type is ServiceType {
    return SERVICE_TYPES.includes(type as ServiceType);
}

export type Verdict = 'ok' | 'warn' | 'fail';

export interface ServiceCheck {
    key: string;
    at: string;
    /** Milliseconds since the epoch. */
    time: number;
    verdict: Verdict;
    /** Short result, e.g. "NOERROR", "200 OK", "41 days left". */
    label: string;
    /** One line of context: the answers, the error, the issuer… */
    detail: string;
    /** Lookup, request or handshake time. Null when the check never got that far. */
    ms: number | null;
    /** Everything else worth reading, for the expanded row. */
    facts: { label: string; value: string }[];
    /** Verbatim output (DNS response, HTTP headers). */
    raw: string;
    /** What an SNMP device returned. */
    values?: SnmpValue[];
}

const num = (v: unknown): number | null => (typeof v === 'number' && Number.isFinite(v) ? v : null);

export function formatMs(ms: number | null | undefined): string {
    if (ms == null) return '–';
    if (ms > 0 && ms < 1) return '<1 ms';
    return ms < 100 ? `${ms.toFixed(1)} ms` : `${Math.round(ms).toLocaleString()} ms`;
}

export function formatBytes(n: number | null | undefined): string {
    if (n == null) return '–';
    if (n < 1024) return `${n} B`;
    if (n < 1024 ** 2) return `${(n / 1024).toFixed(1)} KB`;
    return `${(n / 1024 ** 2).toFixed(1)} MB`;
}

function certDate(raw: unknown): string {
    const d = new Date(String(raw ?? ''));
    return Number.isNaN(d.getTime()) || d.getUTCFullYear() < 1971 ? '' : d.toLocaleDateString();
}

function daysLeft(days: number): string {
    if (days < 0) return 'Expired';
    if (days === 0) return 'Expires today';
    return `${days.toLocaleString()} day${days === 1 ? '' : 's'} left`;
}

function parseDns(p: any): Omit<ServiceCheck, 'key' | 'at' | 'time'> {
    const answers: any[] = Array.isArray(p.answers) ? p.answers : [];
    const code = p.response_code || '';
    // NXDOMAIN is a valid reply, but rarely what anyone set up a probe for.
    const verdict: Verdict = p.error ? 'fail' : code === 'NOERROR' ? 'ok' : code === 'NXDOMAIN' ? 'warn' : 'fail';
    return {
        verdict,
        label: code || (p.error ? 'Failed' : 'No reply'),
        detail: p.error || answers.map(a => a.value).join(', ') || 'No answers returned',
        ms: p.error && !p.query_time_ms ? null : num(p.query_time_ms),
        facts: [
            { label: 'Server', value: p.dns_server || '' },
            { label: 'Record', value: p.record_type || '' },
            { label: 'Protocol', value: String(p.protocol || '').toUpperCase() },
            ...answers.map(a => ({ label: `${a.type || 'Answer'} · TTL ${a.ttl ?? 0}s`, value: String(a.value ?? '') })),
        ],
        raw: p.raw_response || '',
    };
}

function parseHttp(p: any, meta: any): Omit<ServiceCheck, 'key' | 'at' | 'time'> {
    const code = num(p.status_code) ?? 0;
    const expected: number[] = Array.isArray(meta?.expected_status) ? meta.expected_status.map(Number) : [];
    const contentMissing = Boolean(meta?.expected_content) && !p.error && p.content_match === false;
    const statusOk = expected.length ? expected.includes(code) : code > 0 && code < 400;

    let verdict: Verdict = 'ok';
    let detail = [p.content_type, p.body_size != null ? formatBytes(p.body_size) : ''].filter(Boolean).join(' · ');
    if (p.error) { verdict = 'fail'; detail = p.error; }
    else if (!statusOk) {
        verdict = code >= 400 || code === 0 ? 'fail' : 'warn';
        if (expected.length) detail = `Expected status ${expected.join(' or ')}`;
    } else if (contentMissing) { verdict = 'fail'; detail = 'Expected text not found in the page'; }

    const cert = p.certificate_info;
    const text = String(p.status_text || '').trim();
    return {
        verdict,
        label: !code ? 'Failed' : text.startsWith(String(code)) ? text : `${code} ${text}`.trim(),
        detail,
        ms: p.error && !p.total_ms ? null : num(p.total_ms),
        facts: [
            { label: 'URL', value: p.url || '' },
            // A failed request never reports its stages, so zeros would mislead.
            ...(code ? [
                { label: 'DNS lookup', value: formatMs(num(p.dns_lookup_ms)) },
                { label: 'TCP connect', value: formatMs(num(p.tcp_connect_ms)) },
                ...(p.tls_handshake_ms ? [{ label: 'TLS handshake', value: formatMs(num(p.tls_handshake_ms)) }] : []),
                { label: 'First byte', value: formatMs(num(p.first_byte_ms)) },
            ] : []),
            { label: 'Protocol', value: [p.protocol, p.tls_version].filter(Boolean).join(' · ') },
            { label: 'Server address', value: p.remote_addr || '' },
            { label: 'Certificate', value: cert ? [daysLeft(cert.days_until_expiry ?? 0), cert.issuer].filter(Boolean).join(' · ') : '' },
        ],
        raw: p.headers ? Object.keys(p.headers).sort().map(k => `${k}: ${p.headers[k]}`).join('\n') : '',
    };
}

function parseTls(p: any): Omit<ServiceCheck, 'key' | 'at' | 'time'> {
    const cert = p.certificate;
    const days = num(p.days_until_expiry) ?? 0;
    const took = new Date(p.stop_timestamp).getTime() - new Date(p.start_timestamp).getTime();
    return {
        verdict: p.error || p.is_expired ? 'fail' : p.is_expiring_soon ? 'warn' : 'ok',
        label: p.is_expired ? 'Expired' : p.error ? 'Failed' : daysLeft(days),
        detail: p.error || [p.issuer_org || cert?.issuer, p.tls_version].filter(Boolean).join(' · '),
        ms: !p.error && took >= 0 ? took : null,
        facts: [
            { label: 'Subject', value: cert?.subject || '' },
            { label: 'Issuer', value: cert?.issuer || '' },
            { label: 'Valid from', value: certDate(cert?.not_before) },
            { label: 'Valid until', value: certDate(cert?.not_after) },
            { label: 'Protocol', value: [p.tls_version, p.tls_cipher_suite].filter(Boolean).join(' · ') },
            { label: 'Server address', value: p.remote_addr || '' },
            { label: 'Fingerprint', value: p.cert_fingerprint || '' },
        ],
        raw: '',
    };
}

function parseSnmp(p: any): Omit<ServiceCheck, 'key' | 'at' | 'time'> {
    const values: SnmpValue[] = (Array.isArray(p.results) ? p.results : []).map(toSnmpValue);
    const found = values.filter(v => v.found);
    const missing = values.length - found.length;
    // The device description is long and never changes, so other values go first.
    const brief = [...found.filter(v => v.oid !== SYS_DESCR), ...found.filter(v => v.oid === SYS_DESCR)];
    const count = `${found.length} value${found.length === 1 ? '' : 's'}`;
    return {
        verdict: p.error ? 'fail' : found.length ? 'ok' : 'warn',
        label: p.error ? 'Failed' : found.length ? count : 'No values',
        detail: p.error || [
            ...brief.slice(0, 3).map(v => `${v.label}: ${v.value}`),
            missing ? `${missing} not available` : '',
        ].filter(Boolean).join(' · ') || 'The device returned nothing',
        ms: p.error ? null : num(p.query_time_ms),
        facts: values.length
            ? values.map(v => ({ label: v.label, value: v.value }))
            : [{ label: 'Target', value: p.target || '' }, { label: 'Version', value: p.version || '' }],
        raw: '',
        values,
    };
}

/** Parsed checks for one probe, newest first. */
export function toServiceChecks(rows: ProbeData[], probe: Pick<Probe, 'type' | 'metadata'>): ServiceCheck[] {
    return rows
        .map((row, i) => {
            const p = row.payload ?? {};
            const parsed = probe.type === 'DNS' ? parseDns(p) : probe.type === 'TLS' ? parseTls(p)
                : probe.type === 'SNMP' ? parseSnmp(p) : parseHttp(p, probe.metadata);
            return {
                ...parsed,
                facts: parsed.facts.filter(f => f.value),
                key: `${row.created_at}-${row.agent_id}-${i}`,
                at: row.created_at,
                time: new Date(row.created_at).getTime(),
            };
        })
        .sort((a, b) => b.time - a.time);
}

export interface ServiceSummary {
    total: number;
    failed: number;
    /** Share of checks that did not fail, 0–100. Null without checks. */
    successPct: number | null;
    avgMs: number | null;
    p95Ms: number | null;
}

export function summarize(checks: ServiceCheck[]): ServiceSummary {
    const failed = checks.filter(c => c.verdict === 'fail').length;
    const times = checks.filter(c => c.verdict !== 'fail' && c.ms != null).map(c => c.ms!).sort((a, b) => a - b);
    return {
        total: checks.length,
        failed,
        successPct: checks.length ? ((checks.length - failed) / checks.length) * 100 : null,
        avgMs: times.length ? times.reduce((s, v) => s + v, 0) / times.length : null,
        p95Ms: times.length ? times[Math.ceil(times.length * 0.95) - 1]! : null,
    };
}

/** Never rounds a run with failures up to 100%. */
export function formatPct(pct: number | null): string {
    if (pct == null) return '–';
    if (pct === 100 || pct === 0) return `${pct}%`;
    return `${Math.min(99.9, pct).toFixed(1)}%`;
}

/** What the probe does, e.g. "A record via 1.1.1.1:53 (UDP)". */
export function describeProbe(probe: Pick<Probe, 'type' | 'metadata' | 'targets'>): string {
    const m: any = probe.metadata ?? {};
    const target = probe.targets?.[0]?.target ?? '';
    if (probe.type === 'DNS') {
        const via = m.dns_server ? ` via ${m.dns_server}` : '';
        return `${m.record_type || 'A'} record for ${target}${via}${m.protocol ? ` (${String(m.protocol).toUpperCase()})` : ''}`;
    }
    if (probe.type === 'SNMP') {
        // Shared pages don't get these settings.
        const profile = m.profile === 'custom' ? 'custom OIDs' : m.profile ? `${m.profile} profile` : '';
        return [target, m.version ? `SNMP v${m.version}` : 'SNMP', profile].filter(Boolean).join(' · ');
    }
    if (probe.type === 'HTTP') return `${m.method || 'GET'} ${m.url || target}`;
    return target;
}

/**
 * Page title for a literal target. Drops the port of host:port, but keeps
 * URLs and IPv6 addresses readable instead of cutting at the first colon.
 */
export function targetTitle(raw: string): string {
    const target = raw.trim();
    if (/^[a-z][a-z\d+.-]*:\/\//i.test(target)) {
        try {
            const u = new URL(target);
            return u.host + (u.pathname === '/' ? '' : u.pathname);
        } catch {
            return target;
        }
    }
    const bracketed = target.match(/^\[([^\]]+)\]/);
    if (bracketed) return bracketed[1]!;
    if ((target.match(/:/g) ?? []).length > 1) return target;
    return target.split(':')[0] || target;
}

export interface ServiceVerdict {
    status: 'healthy' | 'degraded' | 'critical' | 'unknown';
    headline: string;
    detail: string;
}

/** Below this share of successful checks, a service that works right now is still called degraded. */
export const SERVICE_DEGRADED_PCT = 95;

/**
 * One-sentence answer to "is this service OK?" for a DNS, HTTP or TLS probe.
 * The latest check decides the headline (that is what is true now); failures
 * earlier in the period are reported in the detail, and enough of them
 * (under 95% success) make a currently working service "degraded".
 * `checks` must be newest first, as toServiceChecks returns them.
 */
export function summarizeService(type: string, name: string, checks: ServiceCheck[]): ServiceVerdict {
    const target = name || 'the target';
    const latest = checks[0];
    if (!latest) {
        return {
            status: 'unknown',
            headline: `No results for ${target} in this period`,
            detail: 'Pick a longer time range, or check that the agent is online and the probe is enabled.',
        };
    }
    const s = summarize(checks);
    const n = s.total.toLocaleString();
    const noun = type === 'DNS' ? 'lookup' : type === 'TLS' ? 'handshake' : 'check';
    const nouns = `${noun}${s.total === 1 ? '' : 's'}`;
    const timing = s.avgMs != null
        ? ` ${type === 'DNS' ? 'Answers' : type === 'TLS' ? 'Handshakes' : 'Responses'} took ${formatMs(s.avgMs)} on average${s.p95Ms != null && s.total > 1 ? `, and 95% within ${formatMs(s.p95Ms)}` : ''}.`
        : '';
    const history = s.failed === 0
        ? (s.total === 1 ? `The only ${noun} in this period succeeded.` : `All ${n} ${nouns} in this period succeeded.`)
        : `${s.failed.toLocaleString()} of ${n} ${nouns} in this period failed (${formatPct(s.successPct)} succeeded).`;
    const reason = latest.detail ? `: ${latest.detail.replace(/\.$/, '')}` : '';

    if (latest.verdict === 'fail') {
        const headline =
            type === 'DNS' ? `DNS lookups for ${target} are failing`
            : type === 'TLS' ? (latest.label === 'Expired' ? `The certificate for ${target} has expired` : `The TLS check for ${target} is failing`)
            : type === 'SNMP' ? `${target} is not answering SNMP queries`
            : `${target} is not responding correctly`;
        const what = latest.label === 'Expired' ? 'Browsers and clients will refuse to connect until it is renewed.'
            : `The latest ${noun} ${latest.label && latest.label !== 'Failed' ? `returned ${latest.label}` : 'failed'}${reason}.`;
        return { status: 'critical', headline, detail: `${what} ${history}` };
    }

    if (latest.verdict === 'warn') {
        const headline =
            type === 'DNS' ? `The resolver says ${target} does not exist`
            : type === 'TLS' ? `The certificate for ${target} expires soon`
            : type === 'SNMP' ? `${target} answered, but returned none of the requested values`
            : `${target} returned an unexpected status`;
        const what =
            type === 'DNS' ? `The latest lookup returned ${latest.label}, a valid reply meaning there is no such name. Check the name and record type.`
            : type === 'TLS' ? `${latest.label}. Renew it before then to avoid an outage.`
            : type === 'SNMP' ? 'The device replied, but had nothing for the values this probe asks for. Check the OIDs it is set to read.'
            : `The latest check returned ${latest.label}${reason}.`;
        return { status: 'degraded', headline, detail: `${what} ${history}` };
    }

    const flaky = s.successPct != null && s.successPct < SERVICE_DEGRADED_PCT;
    const okHeadline =
        type === 'DNS' ? `${target} resolves normally`
        : type === 'TLS' ? `The certificate for ${target} is valid`
        : type === 'SNMP' ? `${target} is answering SNMP queries`
        : `${target} is responding normally`;
    const now =
        type === 'DNS' ? `The latest lookup returned ${latest.label}${latest.detail && latest.detail !== 'No answers returned' ? ` (${latest.detail})` : ''}.`
        : type === 'TLS' ? `${latest.label}${latest.detail ? `, issued by ${latest.detail.split(' · ')[0]}` : ''}.`
        : `The latest check returned ${latest.label}.`;
    if (flaky) {
        return {
            status: 'degraded',
            headline: type === 'TLS' ? `The TLS check for ${target} is unreliable` : `${target} is working now, but has been unreliable`,
            detail: `${now} ${history}${timing}`,
        };
    }
    return { status: 'healthy', headline: okHeadline, detail: `${now} ${history}${timing}` };
}

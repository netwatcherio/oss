// Names and formats the values an SNMP check returns.

export interface SnmpResult {
    oid?: string;
    value?: unknown;
    type?: string;
    name?: string;
}

export interface SnmpValue {
    oid: string;
    /** "System name", "Bytes in · 3", or the OID itself when it isn't a known one. */
    label: string;
    value: string;
    /** False when the device has no such value. */
    found: boolean;
}

export const SYS_DESCR = '1.3.6.1.2.1.1.1.0';

// Matched on the OID: the names agents send are not reliable.
const SCALARS: Record<string, string> = {
    [SYS_DESCR]: 'Description',
    '1.3.6.1.2.1.1.2.0': 'Object ID',
    '1.3.6.1.2.1.1.3.0': 'Uptime',
    '1.3.6.1.2.1.1.4.0': 'Contact',
    '1.3.6.1.2.1.1.5.0': 'System name',
    '1.3.6.1.2.1.1.6.0': 'Location',
    '1.3.6.1.2.1.1.7.0': 'Services',
    '1.3.6.1.2.1.2.1.0': 'Number of interfaces',
    '1.3.6.1.2.1.25.2.2.0': 'Memory size',
};
/** Table columns: the rest of the OID is the row, e.g. the interface number. */
const COLUMNS: Record<string, string> = {
    '1.3.6.1.2.1.2.2.1.1': 'Interface index',
    '1.3.6.1.2.1.2.2.1.2': 'Interface name',
    '1.3.6.1.2.1.2.2.1.3': 'Interface type',
    '1.3.6.1.2.1.2.2.1.4': 'Interface MTU',
    '1.3.6.1.2.1.2.2.1.5': 'Interface speed',
    '1.3.6.1.2.1.2.2.1.7': 'Admin status',
    '1.3.6.1.2.1.2.2.1.8': 'Link status',
    '1.3.6.1.2.1.2.2.1.10': 'Bytes in',
    '1.3.6.1.2.1.2.2.1.13': 'Discards in',
    '1.3.6.1.2.1.2.2.1.14': 'Errors in',
    '1.3.6.1.2.1.2.2.1.16': 'Bytes out',
    '1.3.6.1.2.1.2.2.1.19': 'Discards out',
    '1.3.6.1.2.1.2.2.1.20': 'Errors out',
    '1.3.6.1.2.1.31.1.1.1.6': 'Bytes in (64-bit)',
    '1.3.6.1.2.1.31.1.1.1.10': 'Bytes out (64-bit)',
    '1.3.6.1.2.1.25.3.3.1.2': 'Processor load',
    '1.3.6.1.2.1.25.2.3.1.5': 'Storage size (units)',
    '1.3.6.1.2.1.25.2.3.1.6': 'Storage used (units)',
};
const STATUS = ['', 'Up', 'Down', 'Testing', 'Unknown', 'Dormant', 'Not present', 'Lower layer down'];

/** Longest known column that starts this OID, and the row left over. */
function column(oid: string): { base: string; row: string } | null {
    for (let base = oid; base.includes('.'); base = base.slice(0, base.lastIndexOf('.'))) {
        if (COLUMNS[base]) return { base, row: oid.slice(base.length + 1) };
    }
    return null;
}

/** SNMP counts time in hundredths of a second. */
export function formatTicks(ticks: number): string {
    const s = Math.floor(ticks / 100);
    const d = Math.floor(s / 86_400), h = Math.floor((s % 86_400) / 3600), m = Math.floor((s % 3600) / 60);
    if (d) return `${d.toLocaleString()}d ${h}h`;
    if (h) return `${h}h ${m}m`;
    return m ? `${m}m ${s % 60}s` : `${s}s`;
}

function formatNumber(n: number, type: string | undefined, base: string): string {
    if (type === 'timeticks') return formatTicks(n);
    if (base === '1.3.6.1.2.1.2.2.1.7' || base === '1.3.6.1.2.1.2.2.1.8') return STATUS[n] || String(n);
    if (base === '1.3.6.1.2.1.25.3.3.1.2') return `${n}%`;
    if (base === '1.3.6.1.2.1.25.2.2.0') return `${n.toLocaleString()} KB`;
    if (base === '1.3.6.1.2.1.2.2.1.5') return `${n.toLocaleString()} bit/s`;
    // The browser rounds integers this large.
    return `${Math.abs(n) > Number.MAX_SAFE_INTEGER ? '≈ ' : ''}${n.toLocaleString()}`;
}

export function toSnmpValue(r: SnmpResult): SnmpValue {
    const oid = String(r.oid ?? '').replace(/^\./, '');
    const col = SCALARS[oid] ? null : column(oid);
    const label = SCALARS[oid] ?? (col ? COLUMNS[col.base] + (col.row ? ` · ${col.row}` : '') : oid || 'Value');
    // Agents send a missing object as the text "<nil>".
    if (r.value == null || (r.type === 'unknown' && r.value === '<nil>')) {
        return { oid, label, value: 'Not available', found: false };
    }
    const value = typeof r.value === 'number' ? formatNumber(r.value, r.type, col?.base ?? oid) : String(r.value).trim();
    return { oid, label, value: value || '(empty)', found: true };
}

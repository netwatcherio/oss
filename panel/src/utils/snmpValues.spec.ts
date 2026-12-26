import { describe, expect, it } from 'vitest';
import { formatTicks, toSnmpValue } from './snmpValues';

const read = (oid: string, value: unknown, type = 'integer') => {
  const v = toSnmpValue({ oid, value, type, name: '.0' });
  return `${v.label} = ${v.value}`;
};

describe('toSnmpValue', () => {
  it.each([
    // Agents send OIDs with a leading dot.
    ['.1.3.6.1.2.1.1.5.0', 'switch-1', 'string', 'System name = switch-1'],
    ['1.3.6.1.2.1.1.3.0', 9_000_000, 'timeticks', 'Uptime = 1d 1h'],
    ['.1.3.6.1.2.1.2.2.1.8.12', 2, 'integer', 'Link status · 12 = Down'],
    ['.1.3.6.1.2.1.25.3.3.1.2.196608', 7, 'integer', 'Processor load · 196608 = 7%'],
    // 1 and 10 share a prefix as text, not as OIDs.
    ['.1.3.6.1.2.1.2.2.1.10.1', 1500, 'counter32', `Bytes in · 1 = ${(1500).toLocaleString()}`],
    ['.1.3.6.1.4.1.9.1.0', 'x', 'string', '1.3.6.1.4.1.9.1.0 = x'],
    ['.1.3.6.1.2.1.1.6.0', '', 'string', 'Location = (empty)'],
    ['.1.3.6.1.2.1.2.1.0', 0, 'integer', 'Number of interfaces = 0'],
  ])('%s %s', (oid, value, type, want) => expect(read(oid, value, type)).toBe(want));

  it('marks missing objects', () => {
    expect(toSnmpValue({ oid: '.1.2', value: '<nil>', type: 'unknown' })).toMatchObject({ found: false, value: 'Not available' });
    expect(toSnmpValue({ oid: '.1.2', value: null }).found).toBe(false);
    expect(toSnmpValue({}).found).toBe(false);
  });

  it('says when a number is too large to be exact', () => {
    expect(read('.1.3.6.1.2.1.31.1.1.1.6.1', 18446744073709551615, 'counter64')).toContain('≈');
  });
});

it('formats SNMP time', () => {
  expect([0, 4500, 13_000, 400_000].map(formatTicks)).toEqual(['0s', '45s', '2m 10s', '1h 6m']);
});

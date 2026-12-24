import { describe, it, expect } from 'vitest';
import { durationSince, fullDate, shortDate, timeAgo } from './timeAgo';

const now = Date.parse('2026-12-24T12:00:00Z');
const ago = (s: number) => new Date(now - s * 1000).toISOString();

describe('timeAgo', () => {
    it('treats null and Go zero time as never', () => {
        for (const raw of [null, undefined, '', '0001-01-01T00:00:00Z', '0000-12-31T15:47:32-08:12', 'nope']) {
            expect(timeAgo(raw, now)).toBe('Never');
            expect(fullDate(raw)).toBe('');
            expect(shortDate(raw)).toBe('–');
        }
    });
    it('scales units and tolerates a clock ahead of ours', () => {
        expect(timeAgo(ago(-30), now)).toBe('Just now');
        expect(timeAgo(ago(125), now)).toBe('2m ago');
        expect(timeAgo(ago(7300), now)).toBe('2h ago');
        expect(timeAgo(ago(3 * 86400), now)).toBe('3d ago');
    });
});

describe('durationSince', () => {
    it('never goes negative', () => expect(durationSince(ago(-5), now)).toBe('0s'));
    it('shows two units past an hour', () => {
        expect(durationSince(ago(3600 * 2 + 14 * 60), now)).toBe('2h 14m');
        expect(durationSince(ago(86400 + 7200), now)).toBe('1d 2h');
    });
});

import { describe, it, expect, afterEach } from 'vitest';
import { cssVar, seriesColors, chartChrome } from './tokens';

describe('tokens', () => {
    afterEach(() => document.documentElement.removeAttribute('style'));

    it('reads a CSS custom property from <html>', () => {
        document.documentElement.style.setProperty('--nw-text', ' #123456 ');
        expect(cssVar('--nw-text')).toBe('#123456');
    });

    it('falls back when the property is unset', () => {
        expect(cssVar('--nw-does-not-exist', '#abc')).toBe('#abc');
    });

    it('returns eight series colours, live values first', () => {
        document.documentElement.style.setProperty('--nw-series-2', '#00ff00');
        const s = seriesColors();
        expect(s).toHaveLength(8);
        expect(s[1]).toBe('#00ff00');
        expect(s[0]).toBe('#3b82f6');
    });

    it('chartChrome has every key filled', () => {
        expect(Object.values(chartChrome()).every(Boolean)).toBe(true);
    });
});

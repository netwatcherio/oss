// Guard for the design-token migration (docs/ui-ux-improvements.md §1).
// Components should use the `--nw-*` tokens in tokens.css, not hex literals.
// This fails if the number of hex colours in src/ goes UP. When you migrate a
// file and the count drops, lower HEX_BUDGET to the new number so it stays down.
import { describe, it, expect } from 'vitest';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join, relative } from 'node:path';

const HEX_BUDGET = 236;

const SRC = join(__dirname, '..');
// Places where literal colours are the point: the token definitions themselves,
// tests, and print output.
const EXCLUDE = [/^styles\/tokens\.css$/, /\.spec\.ts$/, /\/print\.css$/];
const HEX = /#[0-9a-fA-F]{3,8}\b/g;

function files(dir: string): string[] {
    return readdirSync(dir).flatMap(name => {
        const p = join(dir, name);
        if (statSync(p).isDirectory()) return files(p);
        return /\.(vue|ts|css)$/.test(name) ? [p] : [];
    });
}

function countHex() {
    const perFile: Record<string, number> = {};
    for (const f of files(SRC)) {
        const rel = relative(SRC, f);
        if (EXCLUDE.some(re => re.test(rel))) continue;
        const n = (readFileSync(f, 'utf8').match(HEX) ?? []).length;
        if (n) perFile[rel] = n;
    }
    return perFile;
}

describe('colour budget', () => {
    it('does not add hard-coded hex colours (use --nw-* tokens)', () => {
        const perFile = countHex();
        const total = Object.values(perFile).reduce((a, b) => a + b, 0);
        const top = Object.entries(perFile).sort((a, b) => b[1] - a[1]).slice(0, 5)
            .map(([f, n]) => `${f}: ${n}`).join(', ');
        expect(total, `hex colours in src/: ${total} (budget ${HEX_BUDGET}). Most: ${top}`)
            .toBeLessThanOrEqual(HEX_BUDGET);
    });
});

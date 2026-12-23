// Read design tokens (src/styles/tokens.css) from TypeScript, for renderers
// that can't use CSS variables directly: ApexCharts, D3, canvas and WebGL.
// Values are theme-aware, so read them at render time and re-render when
// the theme changes (themeService exposes listeners).

/** Current value of a CSS custom property on <html>, or `fallback` if unset. */
export function cssVar(name: string, fallback = ''): string {
    if (typeof document === 'undefined') return fallback;
    const v = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    return v || fallback;
}

/** The categorical chart palette (`--nw-series-1…8`), in order. */
export function seriesColors(): string[] {
    const fallback = ['#3b82f6', '#10b981', '#f59e0b', '#8b5cf6', '#ef4444', '#06b6d4', '#f97316', '#64748b'];
    return fallback.map((fb, i) => cssVar(`--nw-series-${i + 1}`, fb));
}

/** Colours for chart chrome: text, gridlines and axis labels. */
export function chartChrome() {
    return {
        text: cssVar('--nw-text', '#0f172a'),
        muted: cssVar('--nw-text-muted', '#64748b'),
        grid: cssVar('--nw-chart-grid', '#e2e8f0'),
        axis: cssVar('--nw-chart-axis', '#64748b'),
        surface: cssVar('--nw-surface', '#ffffff'),
        border: cssVar('--nw-border', '#e2e8f0'),
    };
}

import { onMounted, onUnmounted } from "vue";

/**
 * Visibility-aware polling.
 *
 * - Runs `fn` every `intervalMs` while the tab is visible.
 * - Pauses entirely while the tab is hidden (no background requests piling
 *   up against the controller from forgotten tabs).
 * - On becoming visible again, refreshes immediately if the data is stale.
 * - Never overlaps runs: a tick that lands while the previous call is still
 *   in flight is skipped.
 *
 * Call inside a component's setup. The first run happens on mount unless
 * `immediate` is false (e.g. the component already fetches in onMounted).
 */
export function usePolling(
  fn: () => unknown | Promise<unknown>,
  intervalMs: number,
  opts: { immediate?: boolean } = {},
) {
  let timer: ReturnType<typeof setInterval> | null = null;
  let inFlight = false;
  let lastRun = 0;

  async function run() {
    if (inFlight) return;
    inFlight = true;
    lastRun = Date.now();
    try {
      await fn();
    } finally {
      inFlight = false;
    }
  }

  function start() {
    if (timer) return;
    timer = setInterval(() => {
      if (!document.hidden) run();
    }, intervalMs);
  }

  function stop() {
    if (timer) clearInterval(timer);
    timer = null;
  }

  function onVisibility() {
    if (document.hidden) {
      stop();
      return;
    }
    if (Date.now() - lastRun >= intervalMs) run();
    start();
  }

  onMounted(() => {
    if (opts.immediate !== false) run();
    else lastRun = Date.now();
    if (!document.hidden) start();
    document.addEventListener("visibilitychange", onVisibility);
  });

  onUnmounted(() => {
    stop();
    document.removeEventListener("visibilitychange", onVisibility);
  });

  /** Run now (e.g. a manual refresh); skipped if a run is already in flight. */
  return { refresh: run };
}

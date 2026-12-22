// Turn whatever an API call threw into a sentence a person can read.
//
// Handles axios errors (server JSON bodies like {error}, {message}, {detail}),
// fetch Responses, Error objects and strings. Never returns "[object Object]".

export function errorMessage(err: unknown, fallback = 'Something went wrong. Please try again.'): string {
    if (err == null) return fallback;
    if (typeof err === 'string') return err.trim() || fallback;

    const e = err as any;

    // axios: prefer the server's own explanation
    const data = e.response?.data;
    if (data) {
        if (typeof data === 'string' && data.trim() && !data.trimStart().startsWith('<')) return data.trim();
        for (const key of ['error', 'message', 'detail']) {
            const v = data[key];
            if (typeof v === 'string' && v.trim()) return v.trim();
        }
    }

    if (e.code === 'ECONNABORTED') return 'The server took too long to respond. Please try again.';
    if (e.code === 'ERR_NETWORK' || e.message === 'Network Error') {
        return 'Can\'t reach the server. Check your connection and try again.';
    }

    const status = e.response?.status ?? (typeof e.status === 'number' ? e.status : undefined);
    if (status === 403) return 'You don\'t have permission to do that.';
    if (status === 404) return 'That item no longer exists.';

    // A bare axios message ("Request failed with status code 500") is not helpful.
    if (typeof e.message === 'string' && e.message.trim() && !/^Request failed with status code/.test(e.message)) {
        return e.message.trim();
    }
    return fallback;
}

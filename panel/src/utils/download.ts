// Browser file downloads.

import { getSession } from '@/session';
import { controllerEndpoint } from '@/services/request';

/** Saves a Blob to disk under `filename` via a temporary <a download>. */
export function saveBlob(blob: Blob, filename: string): void {
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    URL.revokeObjectURL(url);
}

/**
 * Fetches a controller path with the session's bearer token and saves the
 * response. Throws on a missing session or a non-2xx response so the caller
 * can show the error in context.
 */
export async function downloadFromController(path: string, filename: string): Promise<void> {
    const token = getSession()?.token;
    if (!token) throw new Error('You must be signed in to download this file.');

    const url = path.startsWith('http') ? path : `${controllerEndpoint()}${path}`;
    const response = await fetch(url, { headers: { Authorization: `Bearer ${token}` } });
    if (!response.ok) {
        throw Object.assign(new Error(`Download failed (HTTP ${response.status}).`), { status: response.status });
    }
    saveBlob(await response.blob(), filename);
}

/** A filesystem-safe version of a user-supplied name. */
export function safeFilename(name: string, fallback = 'download'): string {
    const cleaned = name.replace(/[^a-z0-9]+/gi, '_').replace(/^_+|_+$/g, '');
    return cleaned || fallback;
}

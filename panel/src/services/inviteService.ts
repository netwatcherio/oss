// Calls for the emailed workspace invite link. They go to the controller's
// base URL like every other API call: the panel is usually served from a
// different host, where a relative /invite/<token> is the panel's own page.
import { controllerEndpoint } from '@/services/request';
import type { SessionUser } from '@/session';

export interface InviteInfo {
    workspace_id: number;
    workspace_name: string;
    email: string;
    role: string;
    /** The invited address already has an account, so it signs in rather than signs up. */
    account_exists?: boolean;
}

export type InviteFailure =
    | 'not_found'
    | 'expired'
    | 'used'
    | 'account_exists'
    | 'email_mismatch'
    | 'signed_out'
    | 'unreachable'
    | 'error';

export type InviteResult<T> = { ok: true; data: T } | { ok: false; reason: InviteFailure; message: string };

export interface CompleteResponse {
    token: string;
    user: SessionUser;
    workspace_id: number;
}

const MESSAGES: Record<InviteFailure, string> = {
    not_found: 'This invite link is not valid or has been withdrawn.',
    expired: 'This invite link has expired. Ask for a new invitation.',
    used: 'This invite has already been accepted.',
    account_exists: 'An account already exists for this email. Sign in to accept the invite.',
    email_mismatch: 'This invite was sent to a different email address.',
    signed_out: 'Your session has ended. Sign in again to accept the invite.',
    unreachable: 'Could not reach the NetWatcher server. Check your connection and try again.',
    error: 'Something went wrong with this invite. Try again.',
};

function failure(reason: InviteFailure, message?: string): { ok: false; reason: InviteFailure; message: string } {
    return { ok: false, reason, message: message || MESSAGES[reason] };
}

async function call<T>(path: string, init?: RequestInit): Promise<InviteResult<T>> {
    let resp: Response;
    try {
        resp = await fetch(`${controllerEndpoint()}${path}`, init);
    } catch {
        return failure('unreachable');
    }
    // A reply that is not JSON did not come from the controller (a proxy error
    // page, or the panel's own HTML), so it counts as not reaching it.
    let body: any;
    try {
        body = await resp.json();
    } catch {
        return failure(resp.ok ? 'unreachable' : 'error');
    }
    if (resp.ok) return { ok: true, data: body as T };

    if (body?.code === 'account_exists') return failure('account_exists');
    if (body?.code === 'email_mismatch') return failure('email_mismatch');
    switch (resp.status) {
        case 401: return failure('signed_out');
        case 404: return failure('not_found');
        case 410: return failure('expired');
        case 409: return failure('used');
    }
    return failure('error', typeof body?.error === 'string' ? body.error : undefined);
}

const json = { 'Content-Type': 'application/json' };

export function getInvite(token: string) {
    return call<InviteInfo>(`/invite/${encodeURIComponent(token)}`);
}

/** Sign up through the link: sets a name and password and joins the workspace. */
export function completeInvite(token: string, name: string, password: string) {
    return call<CompleteResponse>(`/invite/${encodeURIComponent(token)}/complete`, {
        method: 'POST', headers: json, body: JSON.stringify({ name, password }),
    });
}

/** Accept as the signed-in account. Refused unless the invite was sent to its address. */
export function acceptInvite(token: string, sessionToken: string) {
    return call<{ workspace_id: number }>(`/invite/${encodeURIComponent(token)}/accept`, {
        method: 'POST', headers: { ...json, Authorization: `Bearer ${sessionToken}` },
    });
}

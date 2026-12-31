import { afterEach, describe, expect, it, vi } from 'vitest';
import { acceptInvite, completeInvite, getInvite } from './inviteService';

function reply(status: number, body: unknown, isJson = true) {
    return {
        ok: status >= 200 && status < 300,
        status,
        json: isJson ? async () => body : async () => { throw new SyntaxError('not json'); },
    } as unknown as Response;
}

afterEach(() => {
    vi.unstubAllGlobals();
    delete (window as any).CONTROLLER_ENDPOINT;
});

describe('inviteService', () => {
    it('calls the controller, not the page the panel is served from', async () => {
        (window as any).CONTROLLER_ENDPOINT = 'https://api.example.test';
        const fetchMock = vi.fn(async () => reply(200, { workspace_id: 2, workspace_name: 'W', email: 'a@b.test', role: 'USER' }));
        vi.stubGlobal('fetch', fetchMock);
        const res = await getInvite('tok');
        expect(fetchMock).toHaveBeenCalledWith('https://api.example.test/invite/tok', undefined);
        expect(res.ok && res.data.workspace_name).toBe('W');
    });

    it('treats an HTML reply as an unreachable server', async () => {
        vi.stubGlobal('fetch', vi.fn(async () => reply(200, null, false)));
        const res = await getInvite('tok');
        expect(res).toMatchObject({ ok: false, reason: 'unreachable' });
    });

    it('reports a network failure as unreachable', async () => {
        vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('failed to fetch'); }));
        expect(await getInvite('tok')).toMatchObject({ ok: false, reason: 'unreachable' });
    });

    it.each([
        [404, {}, 'not_found'],
        [410, {}, 'expired'],
        [409, {}, 'used'],
        [409, { code: 'account_exists' }, 'account_exists'],
        [403, { code: 'email_mismatch' }, 'email_mismatch'],
        [401, {}, 'signed_out'],
        [500, { error: 'boom' }, 'error'],
    ])('maps %i %j to %s', async (status, body, reason) => {
        vi.stubGlobal('fetch', vi.fn(async () => reply(status as number, body)));
        expect(await completeInvite('tok', 'n', 'password1')).toMatchObject({ ok: false, reason });
    });

    it('sends the session token when accepting', async () => {
        const fetchMock = vi.fn(async (_url: string, _init?: RequestInit) => reply(200, { workspace_id: 2 }));
        vi.stubGlobal('fetch', fetchMock);
        await acceptInvite('tok', 'sess');
        expect((fetchMock.mock.calls[0][1]!.headers as Record<string, string>).Authorization).toBe('Bearer sess');
    });
});

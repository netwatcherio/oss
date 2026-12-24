// Admin API Service
// Provides access to site admin endpoints

import request from './request';

interface AdminStats {
    total_users: number;
    admin_users: number;
    pending_users: number;
    total_workspaces: number;
    total_agents: number;
    active_agents: number;
    never_seen_agents: number;
    total_probes: number;
    versions: { version: string; count: number }[];
    generated_at: string;
}

interface WorkspaceStats {
    workspace_id: number;
    workspace_name: string;
    member_count: number;
    agent_count: number;
    active_agents: number;
    probe_count: number;
}

interface AdminUser {
    id: number;
    email: string;
    name: string;
    role: string;
    verified: boolean;
    labels: Record<string, unknown>;
    metadata: Record<string, unknown>;
    last_login_at: string | null;
    created_at: string;
    updated_at: string;
    /** Invited but hasn't set a password yet. List responses only. */
    pending?: boolean;
    workspace_count?: number;
    owned_workspaces?: number;
}

interface AdminWorkspace {
    id: number;
    name: string;
    owner_id: number;
    description: string;
    created_at: string;
    updated_at: string;
}

/** A workspace as listed for admins, with its owner and usage counts. */
interface AdminWorkspaceRow extends AdminWorkspace {
    owner_email: string;
    owner_name: string;
    member_count: number;
    agent_count: number;
    active_agents: number;
    probe_count: number;
}

interface AdminMember {
    id: number;
    workspace_id: number;
    /** 0 while an email invite is pending. */
    user_id: number;
    email: string;
    role: string;
    user_email: string;
    user_name: string;
    invited_at: string | null;
}

interface AdminWorkspaceDetail {
    workspace: AdminWorkspace;
    members: AdminMember[];
    agents: AdminAgent[];
    agent_total: number;
}

type MemberRole = 'VIEWER' | 'USER' | 'ADMIN';

interface AdminAgent {
    id: number;
    workspace_id: number;
    workspace_name: string;
    name: string;
    description: string;
    version: string;
    location: string;
    last_seen_at: string;
    initialized: boolean;
    created_at: string;
    is_global: boolean;
    is_online: boolean;
}

interface PageParams {
    limit?: number;
    offset?: number;
    q?: string;
}

/** Builds a query string, leaving out empty values. */
function qs(params: object): string {
    const out = new URLSearchParams();
    for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== '') out.set(k, String(v));
    return out.toString();
}

interface ListResponse<T> {
    data: T[];
    total?: number;
    limit?: number;
    offset?: number;
}

// Stats
export async function getStats(): Promise<AdminStats> {
    const res = await request.get<AdminStats>('/admin/stats');
    return res.data;
}

export async function getWorkspaceStats(): Promise<ListResponse<WorkspaceStats>> {
    const res = await request.get<ListResponse<WorkspaceStats>>('/admin/workspace-stats');
    return res.data;
}

// Users
export async function listUsers(params: PageParams & { role?: string; status?: string } = {}): Promise<ListResponse<AdminUser>> {
    const res = await request.get<ListResponse<AdminUser>>(`/admin/users?${qs(params)}`);
    return res.data;
}

export async function getUser(id: number): Promise<AdminUser> {
    const res = await request.get<AdminUser>(`/admin/users/${id}`);
    return res.data;
}

export async function updateUser(id: number, data: { email?: string; name?: string; verified?: boolean }): Promise<AdminUser> {
    const res = await request.put<AdminUser>(`/admin/users/${id}`, data);
    return res.data;
}

export async function deleteUser(id: number): Promise<void> {
    await request.delete(`/admin/users/${id}`);
}

export async function setUserRole(id: number, role: 'USER' | 'SITE_ADMIN'): Promise<AdminUser> {
    const res = await request.put<AdminUser>(`/admin/users/${id}/role`, { role });
    return res.data;
}

// Workspaces
export async function listWorkspaces(params: PageParams = {}): Promise<ListResponse<AdminWorkspaceRow>> {
    const res = await request.get<ListResponse<AdminWorkspaceRow>>(`/admin/workspaces?${qs(params)}`);
    return res.data;
}

export async function getWorkspace(id: number): Promise<AdminWorkspaceDetail> {
    const res = await request.get<AdminWorkspaceDetail>(`/admin/workspaces/${id}`);
    return res.data;
}

export async function updateWorkspace(id: number, data: { name?: string; description?: string }): Promise<AdminWorkspace> {
    const res = await request.put<AdminWorkspace>(`/admin/workspaces/${id}`, data);
    return res.data;
}

export async function deleteWorkspace(id: number): Promise<void> {
    await request.delete(`/admin/workspaces/${id}`);
}

/** Makes an existing user the owner; the previous owner becomes an ADMIN member. */
export async function transferOwnership(id: number, userId: number): Promise<void> {
    await request.post(`/admin/workspaces/${id}/transfer-ownership`, { user_id: userId });
}

// Workspace Members

/** Adds an existing account directly; otherwise emails an invite (user_id 0 in the result). */
export async function addMember(workspaceId: number, data: { email: string; role: MemberRole }): Promise<AdminMember> {
    const res = await request.post<AdminMember>(`/admin/workspaces/${workspaceId}/members`, data);
    return res.data;
}

export async function updateMember(workspaceId: number, memberId: number, role: MemberRole): Promise<AdminMember> {
    const res = await request.put<AdminMember>(`/admin/workspaces/${workspaceId}/members/${memberId}`, { role });
    return res.data;
}

export async function removeMember(workspaceId: number, memberId: number): Promise<void> {
    await request.delete(`/admin/workspaces/${workspaceId}/members/${memberId}`);
}

// Agents
export async function listAgents(
    params: PageParams & { status?: string; version?: string; workspace_id?: number } = {},
): Promise<ListResponse<AdminAgent>> {
    const res = await request.get<ListResponse<AdminAgent>>(`/admin/agents?${qs(params)}`);
    return res.data;
}

// Debug / System Status
interface AgentConnection {
    agent_id: number;
    agent_name: string;
    workspace_id: number;
    workspace_name: string;
    conn_id: string;
    client_ip: string;
    connected_at: string;
}

interface WorkspaceGroup {
    workspace_id: number;
    workspace_name: string;
    agent_count: number;
    connections: AgentConnection[];
}

interface DebugConnectionsResponse {
    connected_count: number;
    workspace_count: number;
    connections: AgentConnection[];
    by_workspace: WorkspaceGroup[];
}

export async function getDebugConnections(): Promise<DebugConnectionsResponse> {
    const res = await request.get<DebugConnectionsResponse>('/admin/debug/connections');
    return res.data;
}

// Global Agents
interface GlobalAgentInfo {
    id: number;
    workspace_id: number;
    workspace_name: string;
    name: string;
    description: string;
    version: string;
    location: string;
    last_seen_at: string;
    initialized: boolean;
    created_at: string;
    is_online: boolean;
    is_global: boolean;
    bidirectional_default: boolean;
    cross_workspace_probes: number;
}

export async function listGlobalAgents(): Promise<ListResponse<GlobalAgentInfo>> {
    const res = await request.get<ListResponse<GlobalAgentInfo>>('/admin/global-agents');
    return res.data;
}

export async function setAgentGlobalStatus(id: number, isGlobal: boolean, bidirectionalDefault = true): Promise<AdminAgent> {
    const res = await request.put<AdminAgent>(`/admin/agents/${id}/global`, {
        is_global: isGlobal,
        bidirectional_default: bidirectionalDefault,
    });
    return res.data;
}

// Voice thresholds
type VoiceThresholds = Record<string, unknown>;

interface VoiceThresholdsResponse {
    source: 'defaults' | 'admin';
    /** Zero / empty fields inherit the default. */
    override?: VoiceThresholds;
    effective: VoiceThresholds;
}

export async function getVoiceThresholds(): Promise<VoiceThresholdsResponse> {
    const res = await request.get<VoiceThresholdsResponse>('/admin/voice-thresholds');
    return res.data;
}

export async function getDefaultVoiceThresholds(): Promise<VoiceThresholds> {
    const res = await request.get<VoiceThresholds>('/admin/voice-thresholds/defaults');
    return res.data;
}

export async function setVoiceThresholds(override: VoiceThresholds): Promise<VoiceThresholdsResponse> {
    const res = await request.put<VoiceThresholdsResponse>('/admin/voice-thresholds', override);
    return res.data;
}

export async function clearVoiceThresholds(): Promise<VoiceThresholdsResponse> {
    const res = await request.delete<VoiceThresholdsResponse>('/admin/voice-thresholds');
    return res.data;
}

export type {
    AdminStats, WorkspaceStats, AdminUser, AdminWorkspace, AdminWorkspaceRow, AdminWorkspaceDetail, AdminMember,
    MemberRole, AdminAgent, PageParams, ListResponse, AgentConnection, WorkspaceGroup, DebugConnectionsResponse,
    GlobalAgentInfo, VoiceThresholds, VoiceThresholdsResponse,
};

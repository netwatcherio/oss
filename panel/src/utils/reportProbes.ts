import { ProbeService } from '@/services/apiService';
import type { Agent } from '@/types';

/** A probe as the report forms list it for selection. */
export interface ReportProbeOption {
    id: number;
    name: string;
    type: string;
    target: string;
    agentId: number;
}

/**
 * Lists every probe of the given agents for a report's probe picker. An
 * agent whose probes cannot be read is left out so the rest still load.
 */
export async function loadReportProbes(workspaceId: number | string, agents: Agent[]): Promise<ReportProbeOption[]> {
    const names = new Map(agents.map(a => [a.id, a.name]));
    const perAgent = await Promise.all(agents.map(async agent => {
        try {
            const probes = (await ProbeService.list(workspaceId, agent.id)) ?? [];
            return probes.map(p => {
                const first = p.targets?.[0];
                const target = first?.target
                    || (first?.agent_id != null ? names.get(first.agent_id) || `Agent #${first.agent_id}` : '')
                    || 'N/A';
                return {
                    id: p.id,
                    name: `${agent.name || `Agent #${agent.id}`} probe ${p.id}`,
                    type: p.type || 'UNKNOWN',
                    target,
                    agentId: agent.id,
                };
            });
        } catch {
            return [];
        }
    }));
    return perAgent.flat();
}

import { useQuery } from '@tanstack/react-query';
import { apiClient } from '../client';

export interface UsageMetrics {
    requests_success: number;
    requests_failed: number;
    input_tokens: number;
    output_tokens: number;
    cache_read_tokens: number;
    cache_write_tokens: number;
    cost: number;
    wait_time_total_ms: number;
    ftut_total_ms: number;
    ftut_count: number;
}

export type ModelRow = UsageMetrics & { model_name: string; current_price_mode?: string };
export type UsagePoint = { label: string; requests: number; cost: number };
export type UsagePeriod = '1' | '7' | '30' | 'all';

interface Report {
    models: ModelRow[];
    start: string;
    end: string;
    daily?: UsagePoint[];
    hourly?: UsagePoint[];
}

export function useModelUsage(range: UsagePeriod, model: string, interval: number) {
    return useQuery({
        queryKey: ['stats', 'models', range, model],
        queryFn: () => apiClient.get<Report>('/api/v1/stats/models', { range, model }),
        refetchInterval: interval ? interval * 1000 : false,
    });
}

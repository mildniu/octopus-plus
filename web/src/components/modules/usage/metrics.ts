import type { UsageMetrics } from '@/api/endpoints/model-usage';
import { formatCount, formatMoney, formatTime } from '@/lib/utils';

export function totals(rows: UsageMetrics[]) {
    const sum: UsageMetrics = {
        input_tokens: 0, output_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0,
        cost: 0, requests_success: 0, requests_failed: 0, wait_time_total_ms: 0,
        ftut_total_ms: 0, ftut_count: 0,
    };
    for (const key of Object.keys(sum) as (keyof UsageMetrics)[]) {
        for (const row of rows) sum[key] += row[key];
    }
    return sum;
}

export function values(m: UsageMetrics) {
    const requests = m.requests_success + m.requests_failed;
    return {
        requests, tokens: m.input_tokens + m.output_tokens, cost: m.cost,
        rate: requests ? 100 * m.requests_success / requests : 0,
        elapsed: requests ? m.wait_time_total_ms / requests : 0,
        first: m.ftut_count ? m.ftut_total_ms / m.ftut_count : 0,
        input: m.input_tokens, output: m.output_tokens, failed: m.requests_failed,
        cacheRead: m.cache_read_tokens, cacheWrite: m.cache_write_tokens,
    };
}

export function money(value: number) {
    if (value > 0 && value < 0.01) return value < 0.0001 ? '<$0.0001' : '$' + value.toFixed(4);
    const amount = formatMoney(value).formatted;
    return '$' + amount.value + amount.unit.replace('$', '');
}

export function count(value: number) {
    if (value < 1000) return String(value);
    const n = formatCount(value).formatted;
    return n.value.replace(/\.00$/, '') + n.unit;
}

export function display(key: keyof ReturnType<typeof values> | 'models', value: number) {
    switch (key) {
        case 'requests':
        case 'failed': return value < 1000000 ? value.toLocaleString() : count(value);
        case 'rate': return value.toFixed(1) + '%';
        case 'cost': return money(value);
        case 'elapsed':
        case 'first': {
            if (key === 'first' && !value) return '—';
            const duration = formatTime(value).formatted;
            return duration.value.replace(/\.00$/, '') + duration.unit;
        }
        default: return count(value);
    }
}

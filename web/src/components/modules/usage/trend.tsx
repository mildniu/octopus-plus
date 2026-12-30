import { useTranslations } from 'next-intl';
import { CartesianGrid, Line, LineChart, XAxis, YAxis } from 'recharts';
import type { UsagePoint } from '@/api/endpoints/model-usage';
import { ChartContainer, ChartTooltip, ChartTooltipContent } from '@/components/ui/chart';
import { count, money } from './metrics';

export function Trend({ period, data }: { period: 'hourly' | 'daily'; data: UsagePoint[] }) {
    const t = useTranslations('usage');
    const config = {
        requests: { label: t('requests'), color: 'var(--chart-2)' },
        cost: { label: t('cost'), color: 'var(--foreground)' },
    };
    return (
        <section className="rounded-3xl border border-card-border bg-card text-card-foreground custom-shadow">
            <header className="flex flex-wrap items-center justify-between gap-2 p-5">
                <h2 className="font-semibold">{t(period)}</h2>
                <div className="flex gap-4 text-xs text-muted-foreground">
                    <span className="flex items-center gap-1.5"><span className="w-4 border-t-2 border-chart-2" />{t('requests')}</span>
                    <span className="flex items-center gap-1.5"><span className="w-4 border-t-2 border-dashed border-foreground" />{t('cost')}</span>
                </div>
            </header>
            <ChartContainer config={config} className="h-52 w-full px-1 pb-3 sm:h-60 sm:px-4">
                <LineChart data={data} accessibilityLayer margin={{ top: 8, bottom: 4 }}>
                    <CartesianGrid strokeDasharray="3 3" vertical={false} />
                    <XAxis dataKey="label" axisLine={false} tickLine={false} minTickGap={20}
                        tickFormatter={(label: string) => period === 'daily' ? label.slice(5).replace('-', '/') : label} />
                    <YAxis yAxisId="requests" axisLine={false} tickLine={false} allowDecimals={false} width={42} tickFormatter={count} />
                    <YAxis yAxisId="cost" orientation="right" axisLine={false} tickLine={false} width={62} tickFormatter={money} />
                    <ChartTooltip content={<ChartTooltipContent formatter={(value, name) => (
                        <div className="flex w-full justify-between gap-4 tabular-nums">
                            <span className="text-muted-foreground">{name === 'cost' ? t('cost') : t('requests')}</span>
                            {name === 'cost' ? money(Number(value)) : Number(value).toLocaleString()}
                        </div>
                    )} />} />
                    {(['requests', 'cost'] as const).map(key => (
                        <Line key={key} yAxisId={key} dataKey={key} stroke={config[key].color}
                            strokeDasharray={key === 'cost' ? '5 4' : undefined} strokeWidth={2}
                            dot={data.length < 2} isAnimationActive={false} />
                    ))}
                </LineChart>
            </ChartContainer>
        </section>
    );
}

'use client';

import { useState } from 'react';
import { ArrowLeft, ArrowDownWideNarrow, ChevronRight, RefreshCw, Search, Timer } from 'lucide-react';
import { useTranslations } from 'next-intl';
import { useModelUsage, type ModelRow, type UsagePeriod } from '@/api/endpoints/model-usage';
import { Tabs, TabsList, TabsTrigger } from '@/components/animate-ui/components/animate/tabs';
import { PageWrapper } from '@/components/common/PageWrapper';
import { Input } from '@/components/ui/input';
import { Button } from '@/components/ui/button';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { cn } from '@/lib/utils';
import { display, money, totals, values } from './metrics';
import { Trend } from './trend';

const periods = { '1': 'today', '7': 'last7Days', '30': 'last30Days', all: 'allTime' } as const;
const sorts = ['tokens', 'cost', 'requests', 'rate'] as const;
type Sort = typeof sorts[number];
const columns = ['tokens', 'requests', 'rate', 'input', 'output', 'cost', 'elapsed', 'first'] as const;
const overview = ['requests', 'rate', 'tokens', 'elapsed', 'first', 'models'] as const;
const detail = ['requests', 'failed', 'rate', 'elapsed', 'first', 'tokens', 'input', 'output', 'cacheRead', 'cacheWrite'] as const;
const card = 'rounded-3xl bg-card border-card-border border text-card-foreground custom-shadow';
const rowGrid = '@[880px]:grid @[880px]:grid-cols-[minmax(0,2.6fr)_repeat(8,minmax(0,1fr))_1rem] @[880px]:items-center @[880px]:gap-2';

function Rankings({ rows, search, sort, open }: { rows: ModelRow[]; search: string; sort: Sort; open: (model: string) => void }) {
    const t = useTranslations('usage');
    const list = rows.map(row => ({ name: row.model_name, stats: values(row), mode: row.current_price_mode }))
        .sort((a, b) => b.stats[sort] - a.stats[sort] || a.name.localeCompare(b.name));
    const max = list[0]?.stats[sort] || 1;
    const filtered = list.map((item, index) => ({ ...item, rank: index + 1 }))
        .filter(item => item.name.toLowerCase().includes(search.trim().toLowerCase()));
    if (!filtered.length) return <p className="py-12 text-center text-sm text-muted-foreground">{t(rows.length ? 'noMatch' : 'empty')}</p>;
    return (
        <div className="@container">
            <div className={cn('hidden bg-muted/50 px-5 py-3 text-right text-xs text-muted-foreground', rowGrid)}>
                <span className="text-left">{t('model')}</span>
                {columns.map(k => <span key={k} className={k === sort ? 'font-semibold text-primary' : ''}>{t(k)}</span>)}
            </div>
            <div className="divide-y divide-border/60">
                {filtered.map(({ name, stats, rank, mode }) => (
                    <button type="button" key={name} onClick={() => open(name)}
                        className={cn('group grid w-full grid-cols-4 gap-x-1 gap-y-3 px-4 py-4 text-left text-sm tabular-nums transition-colors hover:bg-muted/50 focus-visible:bg-muted @[880px]:px-5', rowGrid)}>
                        <span className="col-span-full flex min-w-0 items-center gap-2 @[880px]:col-span-1">
                            <span className={cn('grid size-6 shrink-0 place-items-center rounded-lg text-xs font-semibold',
                                rank <= 3 ? 'bg-primary/15 text-primary' : 'text-muted-foreground')}>{rank}</span>
                            <span className="min-w-0 flex-1">
                                <span className="block truncate font-medium" title={name}>{name}</span>
                                <span className="mt-1.5 block h-1 overflow-hidden rounded-full bg-muted">
                                    <span className="block h-full rounded-full bg-chart-1" style={{ width: (100 * stats[sort] / max) + '%' }} />
                                </span>
                            </span>
                            <ChevronRight className="size-4 text-muted-foreground @[880px]:hidden" />
                        </span>
                        {columns.map(k => (
                            <span key={k} title={stats[k].toLocaleString(undefined, { maximumFractionDigits: 6 })}
                                className={cn('text-xs @[360px]:text-sm @[880px]:text-right', k === sort && 'font-semibold',
                                    k === 'rate' && (stats.rate >= 95 ? 'text-primary' : stats.rate < 80 && 'text-destructive'))}>
                                <span className="mb-0.5 block text-xs font-normal text-muted-foreground @[880px]:hidden">{t(k)}</span>
                                {k === 'cost' && stats.cost === 0 && stats.tokens > 0 && mode === 'unpriced'
                                    ? <span className="text-xs text-amber-700 dark:text-amber-400" title={t('missingNote')}>{t('unpriced')}</span>
                                    : display(k, stats[k])}
                            </span>
                        ))}
                        <ChevronRight className="hidden size-4 text-muted-foreground group-hover:text-foreground @[880px]:block" />
                    </button>
                ))}
            </div>
        </div>
    );
}

export function ModelUsage() {
    const t = useTranslations('usage');
    const home = useTranslations('home.summary');
    const [rankPeriod, setRankPeriod] = useState<UsagePeriod>('1');
    const [detailPeriod, setDetailPeriod] = useState<UsagePeriod>('30');
    const [model, setModel] = useState('');
    const [sort, setSort] = useState<Sort>('tokens');
    const [search, setSearch] = useState('');
    const [interval, setIntervalSeconds] = useState('0');
    const range = model ? detailPeriod : rankPeriod;
    const { data, isFetching, isError, refetch } = useModelUsage(range, model, Number(interval));
    const rows = data?.models ?? [];
    const stats = { ...values(totals(rows)), models: rows.length };
    const hasMissing = rows.some(r => r.current_price_mode === 'unpriced' && r.input_tokens + r.output_tokens > 0);
    const unpricedDetail = !!model && hasMissing && stats.cost === 0;

    return (
        <PageWrapper key={model} animateChildren={false} className="h-full min-h-0 overflow-y-auto overscroll-contain space-y-5 pb-28 md:pb-4 rounded-t-3xl">
            <section className={cn(card, '@container p-4 sm:p-5')}>
                {model && (
                    <div className="mb-4 flex items-center gap-3 border-b border-border/60 pb-4">
                        <Button size="sm" variant="secondary" onClick={() => setModel('')}><ArrowLeft />{t('back')}</Button>
                        <h2 className="min-w-0 text-lg font-semibold break-all">{model}</h2>
                    </div>
                )}
                <div className="flex flex-col justify-between gap-4 @2xl:flex-row">
                    <div>
                        <p className="text-xs text-muted-foreground">{home(`headline.${periods[range]}`)}</p>
                        <p className="mt-1 text-4xl font-semibold tracking-tight tabular-nums md:text-5xl" title={unpricedDetail ? t('missingNote') : '$' + stats.cost.toFixed(6)}>
                            {unpricedDetail ? t('unpriced') : data ? money(stats.cost) : '—'}
                        </p>
                    </div>
                    <div className="flex flex-col gap-2 @2xl:items-end">
                        <Tabs value={range} onValueChange={v => (model ? setDetailPeriod : setRankPeriod)(v as UsagePeriod)}>
                            <TabsList className="max-w-full">
                                {Object.entries(periods).map(([key, label]) => (
                                    <TabsTrigger key={key} value={key} className="max-sm:px-1.5 max-sm:text-xs">{home(`periods.${label}`)}</TabsTrigger>
                                ))}
                            </TabsList>
                        </Tabs>
                        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
                            <span className="mr-auto tabular-nums">{data && (data.start === data.end ? data.end : data.start + ' – ' + data.end)}</span>
                            <Select value={interval} onValueChange={setIntervalSeconds}>
                                <SelectTrigger size="sm" aria-label={t('interval')} className="gap-1 border-none px-1 text-xs shadow-none">
                                    <Timer /><SelectValue />
                                </SelectTrigger>
                                <SelectContent>{['0', '5', '10', '20'].map(n => (
                                    <SelectItem key={n} value={n}>{n === '0' ? t('off') : t('auto', { n })}</SelectItem>
                                ))}</SelectContent>
                            </Select>
                            <Button size="icon-sm" variant="ghost" disabled={isFetching} onClick={() => refetch()} title={t('refresh')} aria-label={t('refresh')}>
                                <RefreshCw className={isFetching ? 'animate-spin' : ''} />
                            </Button>
                        </div>
                    </div>
                </div>
                <div className={cn('mt-4 grid grid-cols-2 gap-3 border-t border-border/60 pt-4 tabular-nums', model ? '@[290px]:grid-cols-3 @xl:grid-cols-5' : '@[290px]:grid-cols-3 @2xl:grid-cols-6')}>
                    {(model ? detail : overview).map(k => (
                        <div key={k}>
                            <p className="text-xs text-muted-foreground">{t(k)}</p>
                            <p className="mt-0.5 text-sm font-medium @sm:text-base" title={stats[k].toLocaleString()}>
                                {data && (stats.requests > 0 || !['rate', 'elapsed'].includes(k)) ? display(k, stats[k]) : '—'}
                            </p>
                        </div>
                    ))}
                </div>
                {hasMissing && (
                    <p className="mt-3 text-xs text-amber-700 dark:text-amber-400">{t('missingNote')}</p>
                )}
                {isError && <p role="alert" className="mt-4 text-sm text-destructive">{t('error')}</p>}
            </section>
            {model ? (
                <>
                    {range !== '1' && data?.daily && <Trend period="daily" data={data.daily} />}
                    {data?.hourly && <Trend period="hourly" data={data.hourly} />}
                </>
            ) : (
                <section className={cn(card, 'overflow-hidden')}>
                    <header className="flex flex-wrap items-center justify-between gap-3 p-4 sm:p-5">
                        <h2 className="font-semibold">{t('ranking')}</h2>
                        <div className="flex w-full items-center gap-2 sm:w-auto">
                            <div className="relative min-w-0 flex-1">
                                <Search className="absolute top-2 left-2.5 size-4 text-muted-foreground" />
                                <Input type="search" aria-label={t('search')} placeholder={t('search')} value={search}
                                    onChange={e => setSearch(e.target.value)} className="h-8 pl-8 text-sm sm:w-48" />
                            </div>
                            <Select value={sort} onValueChange={v => setSort(v as Sort)}>
                                <SelectTrigger aria-label={t('sort')} size="sm" className="shrink-0"><ArrowDownWideNarrow /><SelectValue /></SelectTrigger>
                                <SelectContent>{sorts.map(k => <SelectItem key={k} value={k}>{t(k)}</SelectItem>)}</SelectContent>
                            </Select>
                        </div>
                    </header>
                    {data && <Rankings rows={rows} search={search} sort={sort} open={setModel} />}
                </section>
            )}
            <p className="px-3 text-xs leading-5 text-muted-foreground">{t('notes')}</p>
        </PageWrapper>
    );
}

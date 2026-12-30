'use client';

import { useMemo, useState } from 'react';
import { ArrowDownZA, ArrowUpAZ, LayoutGrid, List, LoaderCircle, Plus, Search } from 'lucide-react';
import { useTranslations } from 'next-intl';
import { useModelList, type LLMInfo } from '@/api/endpoints/model';
import { VirtualizedGrid } from '@/components/common/VirtualizedGrid';
import { useToolbarViewOptionsStore } from '@/components/modules/toolbar/view-options-store';
import { Button } from '@/components/ui/button';
import { Switch } from '@/components/ui/switch';
import { Input } from '@/components/ui/input';
import { ModelItem } from './Item';
import { PriceEditor } from './PriceEditor';

export default function PriceList() {
    const t = useTranslations('model');
    const options = useTranslations('toolbar.popover');
    const { data: models, isPending, isError, refetch } = useModelList();
    // Keep the editor mounted when a resize regroups the virtualized cards.
    const [editing, setEditing] = useState<LLMInfo | 'new' | null>(null);
    const [unpriced, setUnpriced] = useState(false);
    const [used, setUsed] = useState(false);
    const [search, setSearch] = useState('');
    const layout = useToolbarViewOptionsStore(s => s.getLayout('model'));
    const sortOrder = useToolbarViewOptionsStore(s => s.getSortOrder('model'));
    const setLayout = useToolbarViewOptionsStore(s => s.setLayout);
    const setSortOrder = useToolbarViewOptionsStore(s => s.setSortOrder);
    const scope = useMemo(() => (models ?? []).filter(m =>
        used ? (m.success_count ?? 0) > 0 : !m.historical
    ), [models, used]);
    const missing = scope.filter(m => m.price_mode === 'unpriced').length;
    const visibleModels = useMemo(() => {
        const term = search.trim().toLowerCase();
        return scope.filter(m => (!unpriced || m.price_mode === 'unpriced') && m.name.toLowerCase().includes(term))
            .sort((a, b) => sortOrder === 'asc' ? a.name.localeCompare(b.name) : b.name.localeCompare(a.name));
    }, [scope, search, sortOrder, unpriced]);
    const ascending = sortOrder === 'asc';
    const grid = layout === 'grid';
    const layoutLabel = grid ? options('list') : options('grid');
    const sortLabel = ascending ? options('nameDesc') : options('nameAsc');

    return (
        <>
            <div className="flex flex-wrap items-center gap-2">
                <div className="relative min-w-0 basis-full sm:flex-1">
                    <Search className="absolute left-3 top-2.5 size-4 text-muted-foreground" />
                    <Input type="search" value={search} placeholder={t('pricing.search')} aria-label={t('pricing.search')}
                        onChange={e => setSearch(e.target.value)} className="rounded-xl pl-9" />
                </div>
                <Button variant="outline" size="icon" className="rounded-xl" title={layoutLabel} aria-label={layoutLabel}
                    onClick={() => setLayout('model', grid ? 'list' : 'grid')}>
                    {grid ? <List /> : <LayoutGrid />}
                </Button>
                <Button variant="outline" size="icon" className="rounded-xl" title={sortLabel} aria-label={sortLabel}
                    onClick={() => setSortOrder('model', ascending ? 'desc' : 'asc')}>
                    {ascending ? <ArrowDownZA /> : <ArrowUpAZ />}
                </Button>
                <Button className="ml-auto rounded-xl" onClick={() => setEditing('new')}><Plus />{t('create.title')}</Button>
                {editing && <PriceEditor model={editing === 'new' ? undefined : editing} close={() => setEditing(null)} />}
            </div>
            <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
                <label className="flex cursor-pointer items-center gap-2">
                    <Switch checked={unpriced} onCheckedChange={setUnpriced} />
                    {t('pricing.onlyMissing')}
                    <span className="rounded-md bg-amber-500/10 px-1.5 text-xs tabular-nums text-amber-700 dark:text-amber-400">{missing}</span>
                </label>
                <label className="flex cursor-pointer items-center gap-2">
                    <Switch checked={used} onCheckedChange={setUsed} />
                    {t('pricing.used')}
                </label>
                <span className="ml-auto text-xs text-muted-foreground" aria-live="polite">{t('pricing.count', { n: visibleModels.length })}</span>
            </div>
            {isPending ? <LoaderCircle className="m-auto size-6 animate-spin text-muted-foreground" />
                : isError ? <Button variant="outline" className="m-auto" onClick={() => refetch()}>{t('pricing.retry')}</Button>
                : !visibleModels.length ? <p className="m-auto text-sm text-muted-foreground">{t('pricing.empty')}</p>
                : (
                    <div className="min-h-0 flex-1">
                        <VirtualizedGrid
                            key={[sortOrder, layout, unpriced, used, search].join(':')}
                            items={visibleModels}
                            layout={layout}
                            columns={{ default: 1, sm: 2, lg: 3 }}
                            estimateItemHeight={grid ? 140 : 114}
                            getItemKey={model => model.name}
                            renderItem={model => <ModelItem model={model} layout={layout} onEdit={setEditing} />}
                        />
                    </div>
                )}
        </>
    );
}

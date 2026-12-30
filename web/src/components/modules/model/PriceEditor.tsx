'use client';

import { useEffect, useState } from 'react';
import { useTranslations } from 'next-intl';
import { useCreateModel, useUpdateModel, usePriceOptions, type LLMInfo, type PriceMode } from '@/api/endpoints/model';
import { Button } from '@/components/ui/button';
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { toast } from '@/components/common/Toast';

const fields = [
    ['input', 'input'], ['output', 'output'],
    ['cache_read', 'cacheRead'], ['cache_write', 'cacheWrite'],
] as const;
const empty = { input: 0, output: 0, cache_read: 0, cache_write: 0 };

export function PriceEditor({ model, close }: { model?: LLMInfo; close: () => void }) {
    const t = useTranslations('model');
    return (
        <Dialog open onOpenChange={open => { if (!open) close(); }}>
            <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto rounded-3xl bg-card p-5 sm:p-6">
                <div className="space-y-1 pr-6">
                    <DialogTitle>{model ? t('pricing.edit') : t('create.title')}</DialogTitle>
                    <DialogDescription>{t('pricing.unit')}</DialogDescription>
                </div>
                <PriceForm model={model} close={close} />
            </DialogContent>
        </Dialog>
    );
}

function PriceForm({ model, close }: { model?: LLMInfo; close: () => void }) {
    const t = useTranslations('model');
    const create = useCreateModel();
    const update = useUpdateModel();
    const mutation = model && !model.historical ? update : create;
    const [name, setName] = useState(model?.name ?? '');
    const [mode, setMode] = useState<PriceMode>(() => {
        if (!model || model.price_mode === 'existing') return 'manual';
        if (model.price_mode === 'unpriced') return model.candidate_count ? 'provider' : model.alias_suggestion ? 'alias' : 'manual';
        return model.price_mode;
    });
    const [source, setSource] = useState(model?.price_mode === 'alias' ? model.price_source ?? '' : '');
    const [search, setSearch] = useState('');
    const [lookup, setLookup] = useState(name);
    useEffect(() => {
        if (model) return;
        const timer = setTimeout(() => setLookup(name.trim()), 300);
        return () => clearTimeout(timer);
    }, [model, name]);
    const needsQuote = mode === 'alias' || mode === 'provider' || mode === 'auto';
    const { data, isPending, isError, refetch } = usePriceOptions(needsQuote && lookup === name.trim() ? lookup : undefined);
    const selectRate = mode === 'provider' || mode === 'alias';
    const id = (row: LLMInfo) => mode === 'provider' ? row.price_source! : row.name;
    const options = (mode === 'provider' ? data?.providers : data?.aliases) ?? [];
    const selected = selectRate ? options.find(row => id(row) === source) : mode === 'auto' ? data?.preset : undefined;
    const matching = options.filter(row => id(row).toLowerCase().includes(search.trim().toLowerCase()));
    const available: PriceMode[] = ['manual', 'auto', 'alias', 'provider', 'free'];
    const disabled = mutation.isPending || !name.trim() || (needsQuote && !selected);

    const submit = (event: React.FormEvent<HTMLFormElement>) => {
        event.preventDefault();
        if (disabled) return;
        const values = new FormData(event.currentTarget);
        const rates = mode === 'manual' ? {
            input: Number(values.get('input')), output: Number(values.get('output')),
            cache_read: Number(values.get('cache_read')), cache_write: Number(values.get('cache_write')),
        } : selected ?? empty;
        if (mode === 'manual' && !fields.some(([key]) => rates[key] > 0)) {
            toast.error(t('pricing.zeroHint'));
            return;
        }
        mutation.mutate({
            name: name.trim(), price_mode: mode, price_source: selectRate ? source : '',
            input: rates.input, output: rates.output, cache_read: rates.cache_read, cache_write: rates.cache_write,
        }, {
            onSuccess: () => {
                toast.success(model ? t('toast.updated') : t('pricing.created'));
                close();
            },
            onError: error => toast.error(model ? t('toast.updateFailed') : t('pricing.createFailed'), { description: error.message }),
        });
    };

    return (
        <form onSubmit={submit} className="grid min-w-0 gap-4">
            <Field>
                <FieldLabel htmlFor="price-name">{t('create.name')}</FieldLabel>
                <Input id="price-name" value={name} onChange={e => { setName(e.target.value); setSource(''); }} required readOnly={!!model} tabIndex={model ? -1 : undefined} className="rounded-xl" />
            </Field>
            <Field>
                <FieldLabel htmlFor="price-mode">{t('pricing.method')}</FieldLabel>
                <Select value={mode} onValueChange={v => {
                    setMode(v as PriceMode);
                    setSource(v === 'alias' && model?.price_mode === 'alias' ? model.price_source ?? '' : '');
                    setSearch('');
                }}>
                    <SelectTrigger id="price-mode" className="w-full rounded-xl"><SelectValue /></SelectTrigger>
                    <SelectContent>
                        {available.map(value => <SelectItem key={value} value={value}>{t(`pricing.${value}`)}</SelectItem>)}
                    </SelectContent>
                </Select>
                <p className="text-xs leading-relaxed text-muted-foreground">{t(`pricing.help.${mode}`)}</p>
            </Field>
            {!!name.trim() && needsQuote && (isPending ? (
                <p className="text-sm text-muted-foreground">{t('pricing.loading')}</p>
            ) : isError ? (
                <Button variant="outline" type="button" onClick={() => refetch()}>{t('pricing.retry')}</Button>
            ) : selectRate ? (
                <div className="grid min-w-0 gap-2">
                    <Input type="search" placeholder={t('pricing.find')} aria-label={t('pricing.find')} value={search}
                        onKeyDown={e => { if (e.key === 'Enter') e.preventDefault(); }} onChange={e => { setSearch(e.target.value); setSource(''); }} className="rounded-xl" />
                    <div className="max-h-40 overflow-y-auto overscroll-contain rounded-xl border">
                        {matching.length === 0 && <p className="p-3 text-sm text-muted-foreground">{t('pricing.noOptions')}</p>}
                        {matching.map(row => (
                            <button type="button" key={id(row)} aria-pressed={source === id(row)} onClick={() => setSource(id(row))}
                                className="flex w-full flex-wrap items-center justify-between gap-x-2 px-3 py-2 text-left text-sm hover:bg-muted aria-pressed:bg-primary/15 aria-pressed:font-semibold">
                                <span className="min-w-0 break-all">{id(row)}</span>
                                <span className="text-xs tabular-nums text-muted-foreground">{t('overlay.input')} ${row.input} · {t('overlay.output')} ${row.output}</span>
                            </button>
                        ))}
                    </div>
                </div>
            ) : !selected && <p className="text-sm text-amber-700 dark:text-amber-400">{t('pricing.noMatch')}</p>)}
            {(mode === 'manual' || selected) && (
                <div className="grid min-w-0 grid-cols-2 gap-3" key={mode}>
                    {selected && <p className="col-span-2 break-all text-sm font-medium">{selectRate ? source : selected.price_source === 'builtin' ? t('pricing.builtin') : selected.price_source}</p>}
                    {fields.map(([key, label]) => (
                        <Field key={key}>
                            <FieldLabel htmlFor={'price-' + key}>{t(`create.${label}`)}</FieldLabel>
                            {selected ? <span className="text-sm tabular-nums">${selected[key]}</span>
                                : <Input id={'price-' + key} name={key} type="number" min="0" step="any" placeholder="0"
                                    defaultValue={model?.[key]} className="rounded-xl" />}
                        </Field>
                    ))}
                </div>
            )}
            <div className="mt-1 flex justify-end gap-2">
                <DialogClose asChild>
                    <Button type="button" variant="outline" className="rounded-xl">{t('overlay.cancel')}</Button>
                </DialogClose>
                <Button type="submit" disabled={disabled} className="rounded-xl">
                    {mutation.isPending ? t('create.submitting') : model ? t('overlay.save') : t('create.submit')}
                </Button>
            </div>
        </form>
    );
}

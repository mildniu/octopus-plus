'use client';

import { memo, useId, useMemo, useState } from 'react';
import { Pencil, Trash2, ArrowDownToLine, ArrowUpFromLine } from 'lucide-react';
import { motion, AnimatePresence } from 'motion/react';
import { useTranslations } from 'next-intl';
import { useDeleteModel, type LLMInfo } from '@/api/endpoints/model';
import { getModelIcon } from '@/lib/model-icons';
import { toast } from '@/components/common/Toast';
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/animate-ui/components/animate/tooltip';
import { ModelDeleteOverlay } from './ItemOverlays';
import { cn } from '@/lib/utils';

interface ModelItemProps {
    model: LLMInfo;
    onEdit: (model: LLMInfo) => void;
    layout?: 'grid' | 'list';
}

export const ModelItem = memo(function ModelItem({ model, onEdit, layout = 'grid' }: ModelItemProps) {
    const t = useTranslations('model');
    const missing = model.price_mode === 'unpriced';
    const source = model.price_source === 'builtin' ? t('pricing.builtin') : model.price_source;
    const isListLayout = layout === 'list';
    const [confirmDelete, setConfirmDelete] = useState(false);
    const deleteLayoutId = useId();
    const deleteModel = useDeleteModel();

    const { Avatar: ModelAvatar, color: brandColor } = useMemo(() => getModelIcon(model.name), [model.name]);

    const handleCancelDelete = () => setConfirmDelete(false);
    const handleConfirmDelete = () => {
        deleteModel.mutate(model.name, {
            onSuccess: () => {
                setConfirmDelete(false);
                toast.success(t('toast.deleted'));
            },
            onError: (error) => {
                setConfirmDelete(false);
                toast.error(t('toast.deleteFailed'), { description: error.message });
            }
        });
    };

    return (
        <article
            className={cn(
                '@container relative rounded-3xl border border-border bg-card flex items-center gap-2 p-3 sm:gap-3 sm:p-4',
                confirmDelete && 'z-50'
            )}
        >
            <div className="hidden shrink-0 @[270px]:block"><ModelAvatar size={44} /></div>

            <div className="flex-1 min-w-0 flex flex-col justify-center gap-2">
                <Tooltip side="top" sideOffset={10} align="start">
                    <TooltipTrigger className='text-base font-semibold text-card-foreground leading-tight truncate'>
                        {model.name}
                    </TooltipTrigger>
                    <TooltipContent key={model.name}>
                        {model.name}
                    </TooltipContent>
                </Tooltip>

                <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
                    <span className={cn('rounded-md px-1.5 py-0.5 font-medium', missing
                        ? 'bg-amber-500/10 text-amber-700 dark:text-amber-400'
                        : 'bg-muted text-foreground')}>{t(`pricing.${model.price_mode}`)}</span>
                    {model.historical && <span>{t('pricing.history')}</span>}
                    {!!model.success_count && <span>{t('pricing.successes', { n: model.success_count })}</span>}
                </div>
                {missing ? (
                    <p className="break-all text-xs text-muted-foreground">
                        {source ? t('pricing.broken', { name: source }) : model.candidate_count
                            ? t('pricing.offers', { n: model.candidate_count }) : model.alias_suggestion
                            ? t('pricing.suggestion', { name: model.alias_suggestion }) : t('pricing.noMatch')}
                    </p>
                ) : model.price_mode !== 'free' && (
                <div className={cn('flex flex-col gap-1.5 text-xs text-muted-foreground @[280px]:text-sm', isListLayout && '@[560px]:flex-row @[560px]:gap-5')}>
                    <p className="flex flex-wrap items-center gap-x-1.5">
                        <ArrowDownToLine className="size-3.5" style={{ color: brandColor }} />
                        {t('card.inputCache')}
                        <span className="tabular-nums">${model.input} / ${model.cache_read}</span>
                    </p>
                    <p className="flex flex-wrap items-center gap-x-1.5">
                        <ArrowUpFromLine className="size-3.5" style={{ color: brandColor }} />
                        {t('card.outputCache')}
                        <span className="tabular-nums">${model.output} / ${model.cache_write}</span>
                    </p>
                </div>
                )}
                {!missing && source && <span className="truncate text-xs text-muted-foreground" title={source}>{source}</span>}
            </div>

            <div
                className={cn(
                    isListLayout
                        ? 'shrink-0 flex flex-col @[450px]:flex-row items-center gap-2 self-center'
                        : 'shrink-0 flex flex-col justify-between self-stretch',
                    confirmDelete && 'invisible pointer-events-none'
                )}
            >
                <button
                    type="button"
                    onClick={() => onEdit(model)}
                    disabled={confirmDelete}
                    className="size-9 flex items-center justify-center rounded-lg bg-muted/60 text-muted-foreground transition-colors hover:bg-muted"
                    title={t('card.edit')} aria-label={t('card.edit')}
                >
                    <Pencil className="size-4" />
                </button>

                {!model.historical && <motion.button
                    layoutId={deleteLayoutId}
                    type="button"
                    onClick={() => setConfirmDelete(true)}
                    disabled={confirmDelete}
                    className="h-9 w-9 flex items-center justify-center rounded-lg bg-destructive/10 text-destructive transition-colors hover:bg-destructive hover:text-destructive-foreground disabled:opacity-50"
                    title={t('card.delete')} aria-label={t('card.delete')}
                >
                    <Trash2 className="size-4" />
                </motion.button>}
            </div>

            <AnimatePresence>
                {confirmDelete && (
                    <ModelDeleteOverlay
                        layoutId={deleteLayoutId}
                        isPending={deleteModel.isPending}
                        onCancel={handleCancelDelete}
                        onConfirm={handleConfirmDelete}
                    />
                )}
            </AnimatePresence>
        </article>
    );
});

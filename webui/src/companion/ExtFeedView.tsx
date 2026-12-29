import { useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import { hasMaskedRichText, RichTextView } from '../shared/RichTextView';
import { type EmptyState, formatUnixTs } from '../shared/types';
import { compGet } from './api';
import {
  type FeedDetailResp,
  type FeedEntry,
  type FeedResp,
  MAX_LOADING_POLLS,
  type ManifestTab,
} from './companionTypes';

export interface EmptyStateCardProps {
  emptyState?: EmptyState;
  fallbackText?: string;
  onAction: (es?: EmptyState) => void;
}

export function EmptyStateCard({ emptyState, fallbackText, onAction }: EmptyStateCardProps) {
  const { t } = useI18n();
  return (
    <div class="card stack" style={{ gap: '8px' }}>
      {emptyState?.title && <strong>{emptyState.title}</strong>}
      <div class="small muted">{emptyState?.message || fallbackText || t('comp.emptyFeed')}</div>
      {emptyState?.action && (
        <div>
          <button type="button" class="primary" onClick={() => onAction(emptyState)}>
            {emptyState.action.label}
          </button>
        </div>
      )}
    </div>
  );
}

export interface ExtFeedViewProps {
  extBase: string;
  activeTab: ManifestTab | null;
  selectedEntry: FeedEntry | null;
  feedData: FeedResp | null;
  sortMode: string;
  loadingPolls: number;
  detailReqSeqRef: { current: number };
  onSetSortMode: (mode: string) => void;
  onSetLoadingPolls: (polls: number) => void;
  onLoadFeed: (opts?: { cursor?: string; refresh?: boolean }) => Promise<void>;
  onSelectEntry: (entry: FeedEntry) => void;
  onExitDetail: () => void;
  onActionErr: (msg: string) => void;
  onEmptyAction: (es?: EmptyState) => void;
  onExtAction: (
    actionId: string,
    value?: number,
    extra?: { itemId?: string; target?: string },
  ) => Promise<void>;
}

function FeedDetailDrawer({
  selectedEntry,
  activeTab,
  revealMasked,
  onToggleReveal,
  onExitDetail,
}: {
  selectedEntry: FeedEntry;
  activeTab: ManifestTab | null;
  revealMasked: boolean;
  onToggleReveal: () => void;
  onExitDetail: () => void;
}) {
  const { t } = useI18n();
  const showMaskToggle =
    hasMaskedRichText(selectedEntry.body) ||
    selectedEntry.children?.some((c) => hasMaskedRichText(c.body)) ||
    activeTab?.maskedToggle;
  return (
    <div class="card stack">
      <div class="row between">
        <button type="button" onClick={onExitDetail}>
          {t('comp.backToList')}
        </button>
        {showMaskToggle && (
          <button type="button" onClick={onToggleReveal}>
            {revealMasked ? t('comp.hideMasked') : t('comp.showMasked')}
          </button>
        )}
      </div>
      {selectedEntry.title && <h2 style={{ margin: '4px 0' }}>{selectedEntry.title}</h2>}
      {(selectedEntry.subtitle || selectedEntry.timestamp || selectedEntry.badge) && (
        <div class="row between small muted">
          <span>{selectedEntry.subtitle || ''}</span>
          <div class="row" style={{ gap: '6px' }}>
            {selectedEntry.badge && <span class="badge">{selectedEntry.badge}</span>}
            {selectedEntry.timestamp ? <span>{formatUnixTs(selectedEntry.timestamp)}</span> : null}
          </div>
        </div>
      )}
      <RichTextView value={selectedEntry.body} revealMasked={revealMasked} />
      {selectedEntry.children && selectedEntry.children.length > 0 && (
        <div class="stack" style={{ borderTop: '1px solid var(--border)', paddingTop: '12px' }}>
          <strong>{t('comp.detailCount', { count: selectedEntry.children.length })}</strong>
          {selectedEntry.children.map((c) => (
            <div key={c.id} class="card inset" style={{ padding: '10px' }}>
              {(c.subtitle || c.timestamp || c.badge) && (
                <div class="row between small muted">
                  <span>{c.subtitle || ''}</span>
                  <div class="row" style={{ gap: '6px' }}>
                    {c.badge && <span class="badge">{c.badge}</span>}
                    {c.timestamp ? <span>{formatUnixTs(c.timestamp)}</span> : null}
                  </div>
                </div>
              )}
              <RichTextView value={c.body} revealMasked={revealMasked} />
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function FeedEntryMeta({ entry }: { entry: FeedEntry }) {
  const hasMeta = Boolean(entry.subtitle || entry.timestamp || (entry.metrics && entry.metrics.length > 0));
  if (!hasMeta) return null;
  return (
    <div class="row between small muted" style={{ gap: '6px', flexWrap: 'wrap', width: '100%' }}>
      <span>{entry.subtitle || ''}</span>
      <div class="row" style={{ gap: '8px' }}>
        {(entry.metrics || []).map((m, i) => (
          <span key={i}>{m}</span>
        ))}
        {entry.timestamp ? <span>{formatUnixTs(entry.timestamp)}</span> : null}
      </div>
    </div>
  );
}

function FeedEntryCard({
  entry,
  canOpenDetail,
  revealMasked,
  onOpenDetail,
  onExtAction,
}: {
  entry: FeedEntry;
  canOpenDetail: boolean;
  revealMasked: boolean;
  onOpenDetail: (entry: FeedEntry) => void;
  onExtAction: (
    actionId: string,
    value?: number,
    extra?: { itemId?: string; target?: string },
  ) => Promise<void>;
}) {
  const hasInnerInteractive = Boolean(entry.body || entry.children?.length || entry.actions?.length);
  if (canOpenDetail && !hasInnerInteractive) {
    return (
      <button
        type="button"
        class="card stack"
        style={{ gap: '8px', width: '100%', textAlign: 'left', alignItems: 'stretch' }}
        onClick={() => onOpenDetail(entry)}
      >
        {(entry.title || entry.badge) && (
          <div class="row between" style={{ gap: '6px', width: '100%' }}>
            {entry.title ? <strong>{entry.title}</strong> : <span />}
            {entry.badge && <span class="badge">{entry.badge}</span>}
          </div>
        )}
        <FeedEntryMeta entry={entry} />
        {entry.summary && <div class="small">{entry.summary}</div>}
      </button>
    );
  }

  return (
    <div class="card stack" style={{ gap: '8px' }}>
      {(entry.title || entry.badge) && (
        <div class="row between" style={{ gap: '6px' }}>
          {entry.title ? (
            canOpenDetail ? (
              <button
                type="button"
                class="ghost"
                style={{ padding: 0, textAlign: 'left', color: 'var(--text)', fontWeight: 600 }}
                onClick={() => onOpenDetail(entry)}
              >
                {entry.title}
              </button>
            ) : (
              <strong>{entry.title}</strong>
            )
          ) : (
            <span />
          )}
          {entry.badge && <span class="badge">{entry.badge}</span>}
        </div>
      )}
      <FeedEntryMeta entry={entry} />
      {entry.summary && !entry.body && <div class="small">{entry.summary}</div>}
      {entry.body && <RichTextView value={entry.body} revealMasked={revealMasked} />}
      {entry.children && entry.children.length > 0 && (
        <div class="stack" style={{ paddingLeft: '10px', borderLeft: '2px solid var(--border)', gap: '6px' }}>
          {entry.children.map((ch) => (
            <div key={ch.id} class="small">
              {(ch.subtitle || ch.badge) && (
                <span class="muted">
                  {ch.badge ? `[${ch.badge}] ` : ''}
                  {ch.subtitle ? `${ch.subtitle}: ` : ''}
                </span>
              )}
              <RichTextView value={ch.body} revealMasked={revealMasked} />
            </div>
          ))}
        </div>
      )}
      {entry.actions && entry.actions.length > 0 && (
        <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
          {entry.actions.slice(0, 2).map((act) => (
            <button
              key={act.actionId}
              type="button"
              class={act.variant === 'danger' ? 'danger' : act.variant === 'primary' ? 'primary' : ''}
              onClick={(e) => {
                e.stopPropagation();
                if (act.confirmText && !window.confirm(act.confirmText)) return;
                void onExtAction(act.actionId, undefined, { itemId: entry.id });
              }}
            >
              {act.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

export function ExtFeedView({
  extBase,
  activeTab,
  selectedEntry,
  feedData,
  sortMode,
  loadingPolls,
  detailReqSeqRef,
  onSetSortMode,
  onSetLoadingPolls,
  onLoadFeed,
  onSelectEntry,
  onExitDetail,
  onActionErr,
  onEmptyAction,
  onExtAction,
}: ExtFeedViewProps) {
  const { t } = useI18n();
  const [revealMasked, setRevealMasked] = useState(false);

  if (selectedEntry) {
    return (
      <FeedDetailDrawer
        selectedEntry={selectedEntry}
        activeTab={activeTab}
        revealMasked={revealMasked}
        onToggleReveal={() => setRevealMasked((v) => !v)}
        onExitDetail={onExitDetail}
      />
    );
  }

  if (activeTab?.primitive !== 'feed') return null;

  const openEntryDetail = async (entry: FeedEntry) => {
    const canOpenDetail = Boolean(activeTab.detailEndpoint && entry.hasDetail !== false);
    if (!canOpenDetail || !extBase || !activeTab.detailEndpoint) return;
    const seq = ++detailReqSeqRef.current;
    onActionErr('');
    try {
      const d = await compGet<FeedDetailResp>(
        `${extBase}${activeTab.detailEndpoint}?id=${encodeURIComponent(entry.id)}`,
      );
      if (seq !== detailReqSeqRef.current) return;
      if (d.status === 'ready' && d.entry) {
        onSelectEntry(d.entry);
      } else {
        onActionErr(t('comp.detailLoadErr', { msg: d.error || 'empty' }));
      }
    } catch (e) {
      if (seq !== detailReqSeqRef.current) return;
      onActionErr(t('comp.detailLoadErr', { msg: (e as Error).message }));
    }
  };

  return (
    <div class="stack" role="tabpanel">
      <div class="row between">
        <div class="row" style={{ gap: '6px' }}>
          {(activeTab.sortOptions || []).map((opt) => (
            <button
              key={opt.value}
              type="button"
              aria-pressed={sortMode === opt.value ? 'true' : 'false'}
              class={sortMode === opt.value ? 'primary' : ''}
              onClick={() => onSetSortMode(opt.value)}
            >
              {opt.label}
            </button>
          ))}
        </div>
        <div class="row" style={{ gap: '6px' }}>
          {activeTab.maskedToggle && (
            <button type="button" onClick={() => setRevealMasked((v) => !v)}>
              {revealMasked ? t('comp.hideMaskedShort') : t('comp.showMaskedShort')}
            </button>
          )}
          <button
            type="button"
            onClick={() => {
              onSetLoadingPolls(0);
              void onLoadFeed({ refresh: true });
            }}
          >
            {t('common.refresh')}
          </button>
        </div>
      </div>

      {feedData?.status === 'loading' && (
        <div class="card row between muted" role="status" aria-live="polite">
          <span>
            {loadingPolls >= MAX_LOADING_POLLS ? t('comp.loadingTimeout') : t('comp.loadingContent')}
          </span>
          {loadingPolls >= MAX_LOADING_POLLS && (
            <button
              type="button"
              onClick={() => {
                onSetLoadingPolls(0);
                void onLoadFeed({ refresh: true });
              }}
            >
              {t('common.retry')}
            </button>
          )}
        </div>
      )}
      {feedData?.status === 'error' && (
        <div class="banner err" role="alert">
          {feedData.error}
        </div>
      )}
      {feedData?.status === 'empty' && (
        <EmptyStateCard
          emptyState={feedData.emptyState}
          fallbackText={t('comp.emptyFeed')}
          onAction={onEmptyAction}
        />
      )}
      {feedData?.status === 'ready' && (
        <div class="stack">
          {(feedData.header || feedData.total !== undefined) && (
            <div class="small muted">
              {feedData.header || ''}
              {feedData.total !== undefined ? t('comp.totalItems', { count: feedData.total }) : ''}
            </div>
          )}
          {(feedData.items || []).length === 0 ? (
            <EmptyStateCard
              emptyState={feedData.emptyState}
              fallbackText={t('comp.emptyFeed')}
              onAction={onEmptyAction}
            />
          ) : (
            (feedData.items || []).map((entry) => (
              <FeedEntryCard
                key={entry.id}
                entry={entry}
                canOpenDetail={Boolean(activeTab.detailEndpoint && entry.hasDetail !== false)}
                revealMasked={revealMasked}
                onOpenDetail={(en) => void openEntryDetail(en)}
                onExtAction={onExtAction}
              />
            ))
          )}
          {feedData.nextCursor && (
            <button type="button" onClick={() => void onLoadFeed({ cursor: feedData.nextCursor })}>
              {t('comp.loadMore')}
            </button>
          )}
        </div>
      )}
    </div>
  );
}

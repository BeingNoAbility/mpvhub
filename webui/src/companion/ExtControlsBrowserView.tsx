import { useI18n } from '../i18n';
import { type EmptyState, handleTabListKeyDown, normalizeOptionChoice } from '../shared/types';
import { compPost } from './api';
import {
  type Breadcrumb,
  type BrowseNode,
  type BrowseResp,
  type BrowseSpec,
  type ExtState,
  MAX_LOADING_POLLS,
  type ManifestTab,
  sanitizeControlId,
} from './companionTypes';
import { EmptyStateCard } from './ExtFeedView';

export interface ExtControlsBrowserViewProps {
  extBase: string;
  activeTab: ManifestTab;
  extState: ExtState;
  browseSpec: BrowseSpec;
  browseQuery: string;
  breadcrumbs: Breadcrumb[];
  browseData: BrowseResp | null;
  loadingPolls: number;
  busyActionKey: string;
  onQueueTune: (patch: Record<string, unknown>, immediate?: boolean) => void;
  onExtAction: (
    actionId: string,
    value?: number,
    extra?: { itemId?: string; target?: string },
  ) => Promise<void>;
  onSelectBrowseTarget: (targetId: string) => void;
  onSetBrowseQuery: (q: string) => void;
  onSetBreadcrumbs: (next: Breadcrumb[] | ((prev: Breadcrumb[]) => Breadcrumb[])) => void;
  onClearBrowseData: () => void;
  onLoadBrowse: (opts: {
    targetId?: string;
    q?: string;
    parentId?: string;
    cursor?: string;
  }) => Promise<void>;
  onRefreshCurrentTab: () => Promise<void>;
  onApplyRevisionedState: (revision: number | undefined, nextState: ExtState, isPatch?: boolean) => void;
  onActionErr: (msg: string) => void;
  onActionMsg: (msg: string) => void;
  onEmptyAction: (es?: EmptyState) => void;
  onSwitchToTabId: (tabId: string) => void;
}

function ControlsTabView({
  activeTab,
  extState,
  onQueueTune,
  onExtAction,
}: Pick<ExtControlsBrowserViewProps, 'activeTab' | 'extState' | 'onQueueTune' | 'onExtAction'>) {
  return (
    <div class="card stack" role="tabpanel">
      <div class="row between">
        <strong>{activeTab.title || activeTab.label}</strong>
        <div class="row" style={{ gap: '6px' }}>
          {(activeTab.toggles || []).map((tg) => {
            const cur = Boolean(extState[tg.key]);
            return (
              <button
                key={tg.key}
                type="button"
                class={cur ? 'primary' : ''}
                onClick={() => onQueueTune({ [tg.key]: !cur }, true)}
              >
                {tg.label ? `${tg.label}: ` : ''}
                {cur ? tg.onLabel : tg.offLabel}
              </button>
            );
          })}
        </div>
      </div>

      {activeTab.metrics && activeTab.metrics.length > 0 && (
        <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
          {activeTab.metrics.map((m) => (
            <span key={m.key} class="badge">
              {m.label}: {String(extState[m.key] ?? '-')}
              {m.unit || ''}
            </span>
          ))}
        </div>
      )}

      {(activeTab.sliders || []).map((sl) => {
        const parsed = Number(extState[sl.key]);
        const fallbackMin = Number.isFinite(sl.min) ? sl.min : 0;
        const raw = Number.isFinite(parsed) ? parsed : fallbackMin;
        const display = sl.format === 'percent' ? `${Math.round(raw * 100)}%` : `${raw}${sl.unit || ''}`;
        const sliderId = sanitizeControlId('comp-sl', sl.key);
        return (
          <div key={sl.key} class="stack" style={{ gap: '4px' }}>
            <div class="row between small">
              <label htmlFor={sliderId}>{sl.label}</label>
              <span>{display}</span>
            </div>
            <input
              id={sliderId}
              type="range"
              min={sl.min}
              max={sl.max}
              step={sl.step}
              value={raw}
              onInput={(e) => onQueueTune({ [sl.key]: Number((e.target as HTMLInputElement).value) })}
            />
          </div>
        );
      })}

      {(activeTab.selects || []).map((sel) => {
        const opts = (sel.options || []).map(normalizeOptionChoice);
        const cur = String(extState[sel.key] ?? '');
        const selectId = sanitizeControlId('comp-sel', sel.key);
        return (
          <div key={sel.key} class="row between">
            <label class="small" htmlFor={selectId}>
              {sel.label}
            </label>
            <select
              id={selectId}
              style={{ width: 'auto', minWidth: '140px' }}
              value={cur}
              onChange={(e) => {
                const raw = (e.target as HTMLSelectElement).value;
                const matched = opts.find((o) => String(o.value) === raw);
                onQueueTune({ [sel.key]: matched ? matched.value : raw }, true);
              }}
            >
              {opts.map((o) => (
                <option key={String(o.value)} value={String(o.value)}>
                  {o.label}
                </option>
              ))}
            </select>
          </div>
        );
      })}

      {(activeTab.steppers || []).map((st) => {
        const parsed = Number(extState[st.key]);
        const cur = Number.isFinite(parsed) ? parsed : 0;
        const u = st.unit || '';
        return (
          <div key={st.key} class="row between">
            <span class="small">
              {st.label}: {cur >= 0 ? '+' : ''}
              {cur.toFixed(1)}
              {u}
            </span>
            <div class="row">
              <button type="button" onClick={() => void onExtAction(st.actionId, -st.step)}>
                -{st.step}
                {u}
              </button>
              <button type="button" onClick={() => void onExtAction(st.actionId, st.step)}>
                +{st.step}
                {u}
              </button>
            </div>
          </div>
        );
      })}

      {activeTab.actions && activeTab.actions.length > 0 && (
        <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
          {activeTab.actions.map((act) => (
            <button
              key={act.actionId}
              type="button"
              class={act.variant === 'primary' ? 'primary' : act.variant === 'danger' ? 'danger' : ''}
              onClick={() => void onExtAction(act.actionId, act.value)}
            >
              {act.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

function BrowserTabView({
  extBase,
  activeTab,
  browseSpec,
  browseQuery,
  breadcrumbs,
  browseData,
  loadingPolls,
  busyActionKey,
  onExtAction,
  onSelectBrowseTarget,
  onSetBrowseQuery,
  onSetBreadcrumbs,
  onClearBrowseData,
  onLoadBrowse,
  onRefreshCurrentTab,
  onApplyRevisionedState,
  onActionErr,
  onActionMsg,
  onEmptyAction,
  onSwitchToTabId,
}: Omit<ExtControlsBrowserViewProps, 'extState' | 'onQueueTune'>) {
  const { t } = useI18n();
  const targets = activeTab.targets || [];

  const handleBrowseNodeClick = async (node: BrowseNode) => {
    if (!extBase) return;
    if (node.expandable) {
      onSetBreadcrumbs((prev) => [...prev, { id: node.id, title: node.title }]);
      void onLoadBrowse({ parentId: node.id });
      return;
    }
    if (!activeTab.selectEndpoint) return;
    onActionErr('');
    try {
      const parent = breadcrumbs[breadcrumbs.length - 1];
      const res = await compPost<{
        ok?: boolean;
        message?: string;
        revision?: number;
        state?: ExtState;
        refreshView?: boolean;
      }>(`${extBase}${activeTab.selectEndpoint}`, {
        target: browseSpec.target?.id || '',
        id: node.id,
        parentId: parent?.id || '',
        parentTitle: parent?.title || '',
        title: node.title,
        badge: node.badge || '',
      });
      if (res.state) onApplyRevisionedState(res.revision, res.state, false);
      onActionMsg(res.message || t('comp.selectedFallback', { title: node.title }));
      if (res.refreshView) void onRefreshCurrentTab();
      if (browseSpec.switchToTabId) onSwitchToTabId(browseSpec.switchToTabId);
    } catch (err) {
      onActionErr(t('comp.selectErr', { msg: (err as Error).message }));
    }
  };

  return (
    <div class="card stack" role="tabpanel">
      <div class="row between" style={{ gap: '6px', flexWrap: 'wrap' }}>
        {targets.length > 0 ? (
          <div
            class="row"
            role="tablist"
            aria-label={activeTab.title || activeTab.label}
            style={{ gap: '6px', flexWrap: 'wrap' }}
          >
            {targets.map((tg) => (
              <button
                key={tg.id}
                type="button"
                role="tab"
                aria-selected={browseSpec.target?.id === tg.id ? 'true' : 'false'}
                class={browseSpec.target?.id === tg.id ? 'primary' : ''}
                onClick={() => onSelectBrowseTarget(tg.id)}
                onKeyDown={(e) =>
                  handleTabListKeyDown(
                    e,
                    targets.map((x) => x.id),
                    browseSpec.target?.id || '',
                    onSelectBrowseTarget,
                  )
                }
              >
                {tg.label}
              </button>
            ))}
          </div>
        ) : (
          <strong class="small muted">{activeTab.title || activeTab.label}</strong>
        )}
        <button type="button" onClick={() => void onRefreshCurrentTab()}>
          {t('common.refresh')}
        </button>
      </div>

      {browseSpec.searchable && (
        <form
          class="row"
          onSubmit={(e) => {
            e.preventDefault();
            onSetBreadcrumbs([]);
            void onLoadBrowse({ q: browseQuery.trim() });
          }}
        >
          <input
            type="search"
            aria-label={browseSpec.placeholder}
            placeholder={browseSpec.placeholder}
            value={browseQuery}
            onInput={(e) => onSetBrowseQuery((e.target as HTMLInputElement).value)}
            style={{ flex: 1 }}
          />
          <button type="submit" class="primary">
            {t('comp.searchBtn')}
          </button>
        </form>
      )}

      {breadcrumbs.length > 0 && (
        <div class="row small" style={{ gap: '6px', flexWrap: 'wrap' }}>
          <button
            type="button"
            onClick={() => {
              onSetBreadcrumbs([]);
              if (browseSpec.initialLoad || browseQuery.trim()) {
                void onLoadBrowse({ q: browseQuery.trim() });
              } else {
                onClearBrowseData();
              }
            }}
          >
            {t('comp.rootDir')}
          </button>
          {breadcrumbs.map((bc, idx) => (
            <button
              key={bc.id}
              type="button"
              class={idx === breadcrumbs.length - 1 ? 'primary' : ''}
              onClick={() => {
                onSetBreadcrumbs(breadcrumbs.slice(0, idx + 1));
                void onLoadBrowse({ parentId: bc.id });
              }}
            >
              / {bc.title}
            </button>
          ))}
        </div>
      )}

      {browseData?.status === 'loading' && (
        <div class="small muted" role="status" aria-live="polite">
          {loadingPolls >= MAX_LOADING_POLLS ? t('comp.loadingTimeout') : t('comp.loadingContent')}
        </div>
      )}
      {browseData?.status === 'error' && (
        <div class="banner err small" role="alert">
          {browseData.error}
        </div>
      )}
      {browseData?.header && <div class="small muted">{browseData.header}</div>}
      {browseData &&
        (browseData.status === 'empty' ||
          (browseData.status === 'ready' && (browseData.items || []).length === 0)) && (
          <EmptyStateCard
            emptyState={browseData.emptyState}
            fallbackText={t('comp.emptyBrowse')}
            onAction={onEmptyAction}
          />
        )}

      <div class="stack">
        {(browseData?.items || []).map((node) => {
          const rowActions = (node.actions || []).slice(0, 2);
          return (
            <div key={node.id} class="row" style={{ gap: '6px', alignItems: 'stretch', flexWrap: 'nowrap' }}>
              <button
                type="button"
                class={node.active ? 'primary' : ''}
                style={{
                  display: 'flex',
                  flexDirection: 'column',
                  alignItems: 'stretch',
                  justifyContent: 'center',
                  textAlign: 'left',
                  flex: 1,
                  minWidth: 0,
                  overflow: 'hidden',
                  gap: '4px',
                }}
                onClick={() => void handleBrowseNodeClick(node)}
              >
                <div
                  class="row between"
                  style={{ gap: '8px', width: '100%', minWidth: 0, flexWrap: 'nowrap' }}
                >
                  <div class="row" style={{ gap: '6px', minWidth: 0, flex: 1, flexWrap: 'nowrap' }}>
                    {node.badge && (
                      <span class="badge" style={{ flexShrink: 0 }}>
                        {node.badge}
                      </span>
                    )}
                    <strong style={{ minWidth: 0, overflowWrap: 'anywhere', wordBreak: 'break-word' }}>
                      {node.title}
                    </strong>
                  </div>
                  {node.expandable && (
                    <span class="small muted" style={{ flexShrink: 0 }} aria-hidden="true">
                      →
                    </span>
                  )}
                </div>
                {node.subtitle && (
                  <div class="small muted" style={{ minWidth: 0, overflowWrap: 'anywhere' }}>
                    {node.subtitle}
                  </div>
                )}
              </button>
              {rowActions.length > 0 && (
                <div class="row" style={{ gap: '4px', flexShrink: 0 }}>
                  {rowActions.map((act) => {
                    const key = `${act.actionId}:${node.id}`;
                    return (
                      <button
                        key={act.actionId}
                        type="button"
                        class={
                          act.variant === 'danger' ? 'danger' : act.variant === 'primary' ? 'primary' : ''
                        }
                        disabled={Boolean(busyActionKey)}
                        onClick={(e) => {
                          e.stopPropagation();
                          if (act.confirmText && !window.confirm(act.confirmText)) return;
                          void onExtAction(act.actionId, undefined, {
                            itemId: node.id,
                            target: browseSpec.target?.id || '',
                          });
                        }}
                      >
                        {busyActionKey === key ? '…' : act.label}
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          );
        })}
        {browseData?.nextCursor && (
          <button
            type="button"
            onClick={() => {
              const parent = breadcrumbs[breadcrumbs.length - 1];
              void onLoadBrowse({
                targetId: browseSpec.target?.id || '',
                q: browseQuery.trim(),
                parentId: parent?.id,
                cursor: browseData.nextCursor,
              });
            }}
          >
            {t('comp.loadMore')}
          </button>
        )}
      </div>
    </div>
  );
}

export function ExtControlsBrowserView(props: ExtControlsBrowserViewProps) {
  if (props.activeTab.primitive === 'controls') {
    return (
      <ControlsTabView
        activeTab={props.activeTab}
        extState={props.extState}
        onQueueTune={props.onQueueTune}
        onExtAction={props.onExtAction}
      />
    );
  }
  if (props.activeTab.primitive === 'browser') {
    return <BrowserTabView {...props} />;
  }
  return null;
}

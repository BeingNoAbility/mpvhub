import { useMemo, useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import { handleTabListKeyDown, type PublicInstance } from '../shared/types';
import { InputConfModals } from './inputconf/InputConfModals';
import { buildConflictMap, buildWorkingUserRows, sourceLabelKey } from './inputconf/inputConfHelpers';
import { LiveBindingsInspector } from './inputconf/LiveBindingsInspector';
import { PresetBindingsList } from './inputconf/PresetBindingsList';
import { UserAndPluginBindings } from './inputconf/UserAndPluginBindings';
import { useInputConfController } from './inputconf/useInputConfController';
import { useUiMode } from './uiMode';

export interface InputConfPanelProps {
  instances: PublicInstance[];
  activeInstance?: PublicInstance | null;
  inputConfVersion?: number;
  onOpenStorePkg?: (pkgId: string, tab: 'ext' | 'settings' | 'shortcuts') => void;
  onOpenSettings?: () => void;
}

type ProSubTab = 'bindings' | 'presets' | 'live';
const PRO_TABS: readonly ProSubTab[] = ['bindings', 'presets', 'live'];

export default function InputConfPanel({
  instances,
  inputConfVersion = 0,
  onOpenStorePkg,
  onOpenSettings,
}: InputConfPanelProps) {
  const { t } = useI18n();
  const { isSimple, isPro } = useUiMode();
  const [query, setQuery] = useState('');
  const [proTab, setProTab] = useState<ProSubTab>('bindings');
  const ctrl = useInputConfController(inputConfVersion);

  const workingUserRows = useMemo(
    () => buildWorkingUserRows(ctrl.data?.userBindings || [], ctrl.editsByLine, ctrl.newEdits),
    [ctrl.data?.userBindings, ctrl.editsByLine, ctrl.newEdits],
  );
  const activeUserRows = useMemo(
    () => workingUserRows.filter((r) => r.pendingKind !== 'deleted'),
    [workingUserRows],
  );
  const conflictsByKey = useMemo(() => buildConflictMap(ctrl.data?.conflicts), [ctrl.data?.conflicts]);

  if (ctrl.loading) {
    return (
      <div class="card muted" role="status" aria-live="polite">
        {t('inputconf.loading')}
      </div>
    );
  }
  if (!ctrl.data) {
    return (
      <div class="card banner err" role="alert">
        {ctrl.msg?.text || t('inputconf.loadErr', { msg: 'empty' })}
      </div>
    );
  }

  const searchPlaceholder =
    isPro && proTab === 'live' ? t('inputconf.liveSearchPlaceholder') : t('inputconf.searchPlaceholder');

  return (
    <div class="stack">
      <div class="card stack" style={{ gap: '12px' }}>
        <div class="row between" style={{ gap: '10px', flexWrap: 'wrap' }}>
          <div>
            <h2 style={{ margin: '0 0 4px' }}>{isPro ? t('inputconf.title') : t('inputconf.simpleTitle')}</h2>
            <div class="small muted">
              {isPro
                ? t('inputconf.subtitle', {
                    dir: ctrl.data.env.configDir,
                    user: activeUserRows.length,
                    managed: ctrl.data.managedBindings.length,
                    conflicts: ctrl.data.conflicts.length,
                  })
                : t('inputconf.simpleSubtitle')}
            </div>
          </div>
          <div class="row" style={{ gap: '8px' }}>
            {ctrl.pendingEdits.length > 0 && (
              <>
                <span class="badge warn">
                  {t('inputconf.dirtyBadge', { count: ctrl.pendingEdits.length })}
                </span>
                <button type="button" disabled={ctrl.busy} onClick={ctrl.discardAll}>
                  {t('inputconf.discardBtn')}
                </button>
              </>
            )}
            {(isPro || ctrl.data.snapshots.length > 0) && (
              <button
                type="button"
                aria-expanded={ctrl.showSnaps ? 'true' : 'false'}
                onClick={() => ctrl.setShowSnaps((v) => !v)}
              >
                {t('inputconf.snapshotsBtn', { count: ctrl.data.snapshots.length })}
              </button>
            )}
            <button
              type="button"
              class="primary"
              disabled={ctrl.busy || ctrl.pendingEdits.length === 0}
              onClick={() => void ctrl.runStage()}
            >
              {isPro ? t('inputconf.stageBtn') : t('inputconf.simpleStageBtn')}
            </button>
          </div>
        </div>

        <div class="row between" style={{ gap: '10px', flexWrap: 'wrap' }}>
          {isPro && (
            <div class="seg-group" role="tablist">
              {PRO_TABS.map((tabId) => (
                <button
                  key={tabId}
                  type="button"
                  role="tab"
                  aria-selected={proTab === tabId ? 'true' : 'false'}
                  class={`seg-btn ${proTab === tabId ? 'active' : ''}`}
                  onClick={() => setProTab(tabId)}
                  onKeyDown={(e) =>
                    handleTabListKeyDown(e, PRO_TABS, proTab, (next) => setProTab(next as ProSubTab))
                  }
                >
                  {t(
                    tabId === 'bindings'
                      ? 'inputconf.tabBindings'
                      : tabId === 'presets'
                        ? 'inputconf.tabPresets'
                        : 'inputconf.tabLive',
                  )}
                </button>
              ))}
            </div>
          )}
          <div style={{ minWidth: '220px', flex: '1 1 260px', maxWidth: '340px' }}>
            <input
              type="search"
              aria-label={searchPlaceholder}
              placeholder={searchPlaceholder}
              value={query}
              onInput={(e) => setQuery((e.target as HTMLInputElement).value)}
            />
          </div>
        </div>
      </div>

      {ctrl.msg && (
        <div
          class={ctrl.msg.kind === 'err' ? 'banner err' : 'banner ok'}
          role={ctrl.msg.kind === 'err' ? 'alert' : 'status'}
          aria-live={ctrl.msg.kind === 'err' ? undefined : 'polite'}
        >
          {ctrl.msg.text}
        </div>
      )}

      {ctrl.data.conflicts.length > 0 && (
        <details class="card disclosure">
          <summary>{t('inputconf.conflictSummary', { count: ctrl.data.conflicts.length })}</summary>
          <div class="stack small" style={{ gap: '6px', marginTop: '10px' }}>
            {ctrl.data.conflicts.map((c) => (
              <div
                key={`${c.section || ''}-${c.normKey}`}
                class="row between card inset"
                style={{ padding: '7px 10px' }}
              >
                <code>{c.section ? `{${c.section}} ${c.normKey}` : c.normKey}</code>
                <span class="badge ok">
                  {t('inputconf.conflictWinner', {
                    owner: c.winner.owner,
                    source: t(sourceLabelKey(c.winner.source)),
                  })}
                </span>
              </div>
            ))}
          </div>
        </details>
      )}

      <InputConfModals
        snapshots={ctrl.data.snapshots}
        showSnaps={ctrl.showSnaps}
        staged={ctrl.staged}
        conflict={ctrl.conflict}
        highRiskConfirm={ctrl.highRiskConfirm}
        isPro={isPro}
        busy={ctrl.busy}
        onCloseSnaps={() => ctrl.setShowSnaps(false)}
        onRollback={(id) => void ctrl.runRollback(id)}
        onCloseStage={() => ctrl.setStaged(null)}
        onCommit={() => void ctrl.runCommit()}
        onCloseConflict={() => ctrl.setConflict(null)}
        onReloadFromDisk={() => void ctrl.loadState(false)}
        onForceCommit={(actualRev) => void ctrl.runCommit({ overrideRev: actualRev })}
        onCloseHighRisk={() => ctrl.setHighRiskConfirm(null)}
        onConfirmHighRisk={() => void ctrl.runCommit({ acknowledgeHighRisk: true })}
      />

      {(isSimple || proTab === 'presets') && (
        <PresetBindingsList
          catalog={ctrl.data.catalog}
          activeUserRows={activeUserRows}
          conflictsByKey={conflictsByKey}
          query={query}
          isPro={isPro}
          busy={ctrl.busy}
          onUpsertPreset={ctrl.upsertEdit}
          onResetPreset={ctrl.resetDraftIds}
        />
      )}

      {(isSimple || proTab === 'bindings') && (
        <UserAndPluginBindings
          rows={workingUserRows}
          managedBindings={ctrl.data.managedBindings}
          scriptOptBindings={ctrl.data.scriptOptBindings}
          hostBridgeBinding={ctrl.data.hostBridgeBinding}
          pluginTargets={ctrl.data.pluginTargets}
          conflictsByKey={conflictsByKey}
          query={query}
          isPro={isPro}
          busy={ctrl.busy}
          onAddBinding={(item) => ctrl.upsertEdit({ draftId: null, lineNo: 0, ...item })}
          onUpdateRow={(row, patch) =>
            ctrl.upsertEdit({ draftId: row.draftId, lineNo: row.lineNo, ...patch })
          }
          onDeleteRow={(row) => ctrl.resetDraftIds([row.draftId])}
          onUndoRow={ctrl.undoRow}
          onOpenStorePkg={onOpenStorePkg}
          onOpenSettings={onOpenSettings}
        />
      )}

      {isPro && proTab === 'live' && (
        <LiveBindingsInspector
          attachedWindows={ctrl.data.attachedWindows}
          instances={instances}
          query={query}
        />
      )}
    </div>
  );
}

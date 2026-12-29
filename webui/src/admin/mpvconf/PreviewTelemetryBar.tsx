import { useState } from 'preact/hooks';
import { useI18n } from '../../i18n';
import { IconBolt, IconRefresh } from '../../shared/Icons';
import type { PublicInstance } from '../../shared/types';
import { adminPost } from '../api';
import {
  cleanDraftOptions,
  type MpvConfResp,
  type PreviewStatus,
  resolveDetectedMpvVersion,
} from './mpvConfHelpers';

export interface PreviewTelemetryBarProps {
  data: MpvConfResp;
  draft: Record<string, string>;
  isPro: boolean;
  isDirty: boolean;
  dirtyCount: number;
  busy: boolean;
  showSnaps: boolean;
  preview: PreviewStatus;
  targetInstance: PublicInstance | null;
  msg: { kind: 'ok' | 'err'; text: string } | null;
  showStoreNext: boolean;
  showDoctorReturn: boolean;
  onDiscardDraft: () => void;
  onToggleSnaps: () => void;
  onStage: () => void;
  onPreviewUpdated: (st: PreviewStatus) => void;
  onMsg: (msg: { kind: 'ok' | 'err'; text: string } | null) => void;
  onOpenStore?: () => void;
  onDismissStoreNext: () => void;
  onOpenDoctor?: () => void;
  onDismissDoctorReturn: () => void;
}

function LivePreviewRow({
  preview,
  targetInstance,
  isPro,
  previewBusy,
  onAttach,
  onStartSandbox,
  onStop,
}: {
  preview: PreviewStatus;
  targetInstance: PublicInstance | null;
  isPro: boolean;
  previewBusy: boolean;
  onAttach: () => void;
  onStartSandbox: () => void;
  onStop: () => void;
}) {
  const { t } = useI18n();
  const dropsClass = preview.telemetryGray ? 'badge' : preview.deltaDrops3s > 3 ? 'badge err' : 'badge ok';
  return (
    <div class="row between card inset" style={{ padding: '10px 14px' }}>
      <div class="row small">
        <span class={preview.active ? 'badge ok' : 'badge'}>
          {preview.active
            ? preview.mode === 'sandbox'
              ? t('mpvconf.previewSandbox')
              : t('mpvconf.previewExternal')
            : t('mpvconf.previewIdle')}
        </span>
        {preview.active && (
          <>
            <span class={preview.hwdecFallback ? 'badge warn' : 'badge ok'}>
              {t('mpvconf.hwdecLabel', {
                val: `${preview.hwdecCurrent || t('mpvconf.hwdecSoft')}${preview.hwdecFallback ? t('mpvconf.hwdecFallback') : ''}`,
              })}
            </span>
            <span class={dropsClass}>
              {t('mpvconf.dropsLabel', {
                val: preview.telemetryGray ? t('mpvconf.dropsGray') : preview.deltaDrops3s,
              })}
            </span>
            <span class="badge">{t('mpvconf.fpsLabel', { val: preview.estimatedVfFps || 0 })}</span>
          </>
        )}
      </div>
      <div class="row">
        {!preview.active ? (
          <>
            {targetInstance && (
              <button type="button" disabled={previewBusy} onClick={onAttach}>
                <IconBolt size={13} />
                <span>
                  {t('mpvconf.attachBtn', { name: targetInstance.displayName }).replace(/^⚡\s*/, '')}
                </span>
              </button>
            )}
            {isPro && (
              <button type="button" disabled={previewBusy} onClick={onStartSandbox}>
                <IconRefresh size={13} />
                <span>{t('mpvconf.sandboxBtn').replace(/^🔄\s*/, '')}</span>
              </button>
            )}
          </>
        ) : (
          <>
            {isPro && preview.mode === 'external' && (
              <button type="button" disabled={previewBusy} onClick={onStartSandbox}>
                <IconRefresh size={13} />
                <span>{t('mpvconf.sandboxBtn').replace(/^🔄\s*/, '')}</span>
              </button>
            )}
            <button type="button" class="danger" disabled={previewBusy} onClick={onStop}>
              {t('mpvconf.stopBtn')}
            </button>
          </>
        )}
      </div>
    </div>
  );
}

export function PreviewTelemetryBar({
  data,
  draft,
  isPro,
  isDirty,
  dirtyCount,
  busy,
  showSnaps,
  preview,
  targetInstance,
  msg,
  showStoreNext,
  showDoctorReturn,
  onDiscardDraft,
  onToggleSnaps,
  onStage,
  onPreviewUpdated,
  onMsg,
  onOpenStore,
  onDismissStoreNext,
  onOpenDoctor,
  onDismissDoctorReturn,
}: PreviewTelemetryBarProps) {
  const { t } = useI18n();
  const [previewBusy, setPreviewBusy] = useState(false);
  const showPreviewBar = isPro || preview.active || Boolean(targetInstance);
  const resolvedVer =
    resolveDetectedMpvVersion(data.capabilities?.version, data.capabilities?.versionLine) ||
    (data.env.mpvFound || (data.capabilities?.optionCount || 0) > 0
      ? t('doctor.detected')
      : t('mpvconf.unknownVer'));

  const runPreviewAction = async (
    path: string,
    body: Record<string, unknown>,
    okText: string,
    errFormatter?: (m: string) => string,
  ) => {
    if (previewBusy) return;
    setPreviewBusy(true);
    onMsg(null);
    try {
      const st = await adminPost<PreviewStatus>(path, body);
      onPreviewUpdated(st);
      onMsg({ kind: 'ok', text: okText });
    } catch (e) {
      const m = (e as Error).message;
      onMsg({ kind: 'err', text: errFormatter ? errFormatter(m) : m });
    } finally {
      setPreviewBusy(false);
    }
  };

  const attachPreview = () => {
    if (!targetInstance) return;
    void runPreviewAction(
      '/api/admin/preview/attach',
      { instanceId: targetInstance.instanceId },
      t('mpvconf.attachOk', { name: targetInstance.displayName }),
    );
  };

  const startSandboxPreview = () => {
    void runPreviewAction(
      '/api/admin/preview/sandbox',
      { globalOptions: cleanDraftOptions(draft), instanceId: targetInstance?.instanceId || '' },
      t('mpvconf.sandboxOk'),
    );
  };

  const stopPreview = () => {
    const prevMode = preview.mode;
    void runPreviewAction(
      '/api/admin/preview/stop',
      { commit: false },
      prevMode === 'external' ? t('mpvconf.stopExternalOk') : t('mpvconf.stopSandboxOk'),
      (m) => t('mpvconf.stopErr', { msg: m }),
    );
  };

  return (
    <>
      <div class="card stack" style={{ gap: '12px' }}>
        <div class="row between">
          <div>
            <h2 style={{ margin: '0 0 4px' }}>{isPro ? t('mpvconf.title') : t('mpvconf.simpleTitle')}</h2>
            <div class="small muted">
              {isPro
                ? t('mpvconf.subtitle', {
                    dir: data.env.configDir,
                    ver: resolvedVer,
                    count: data.capabilities?.optionCount || 0,
                  })
                : t('mpvconf.simpleSubtitle')}
            </div>
          </div>
          <div class="row">
            {isDirty && <span class="badge warn">{t('mpvconf.dirtyBadge', { count: dirtyCount })}</span>}
            {isDirty && (
              <button type="button" disabled={busy} onClick={onDiscardDraft}>
                {t('mpvconf.discardDraftBtn')}
              </button>
            )}
            {isPro && (
              <button type="button" aria-expanded={showSnaps ? 'true' : 'false'} onClick={onToggleSnaps}>
                {t('mpvconf.snapshotsBtn', { count: data.snapshots?.length || 0 })}
              </button>
            )}
            <button type="button" class="primary" onClick={onStage} disabled={busy}>
              {isPro ? t('mpvconf.stageBtn') : t('mpvconf.simpleStageBtn')}
            </button>
          </div>
        </div>

        {showPreviewBar && (
          <LivePreviewRow
            preview={preview}
            targetInstance={targetInstance}
            isPro={isPro}
            previewBusy={previewBusy}
            onAttach={attachPreview}
            onStartSandbox={startSandboxPreview}
            onStop={stopPreview}
          />
        )}
      </div>

      {msg && (
        <div
          class={msg.kind === 'err' ? 'banner err' : 'banner ok'}
          role={msg.kind === 'err' ? 'alert' : 'status'}
          aria-live={msg.kind === 'err' ? undefined : 'polite'}
        >
          {msg.text}
        </div>
      )}

      {showStoreNext && onOpenStore && (
        <div class="card inset row between" role="status" aria-live="polite" style={{ padding: '10px 14px' }}>
          <span class="small">{t('mpvconf.wizardNextStore')}</span>
          <button
            type="button"
            class="primary small"
            onClick={() => {
              onDismissStoreNext();
              onOpenStore();
            }}
          >
            {t('mpvconf.wizardOpenStoreBtn')}
          </button>
        </div>
      )}

      {showDoctorReturn && onOpenDoctor && (
        <div class="card inset row between" role="status" aria-live="polite" style={{ padding: '10px 14px' }}>
          <span class="small">
            {isPro ? t('mpvconf.doctorReturnHint') : t('mpvconf.simpleDoctorReturnHint')}
          </span>
          <button
            type="button"
            class="primary small"
            onClick={() => {
              onDismissDoctorReturn();
              onOpenDoctor();
            }}
          >
            {isPro ? t('mpvconf.doctorReturnBtn') : t('mpvconf.simpleDoctorReturnBtn')}
          </button>
        </div>
      )}
    </>
  );
}

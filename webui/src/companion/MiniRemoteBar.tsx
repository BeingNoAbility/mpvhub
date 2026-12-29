import { useEffect, useRef, useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import { formatTime } from '../shared/types';
import { compPost } from './api';
import type { CompanionManifest, ExtState, MpvWindowState } from './companionTypes';

export interface MiniRemoteBarProps {
  selectedId: string;
  extBase: string;
  seekResetTick: number;
  mpvState: MpvWindowState;
  manifest: CompanionManifest | null;
  extState: ExtState;
  draggingUntilRef: { current: number };
  onMpvState: (next: MpvWindowState) => void;
  onActionErr: (msg: string) => void;
  onExtAction: (actionId: string, value?: number) => Promise<void>;
}

export function MiniRemoteBar({
  selectedId,
  extBase,
  seekResetTick,
  mpvState,
  manifest,
  extState,
  draggingUntilRef,
  onMpvState,
  onActionErr,
  onExtAction,
}: MiniRemoteBarProps) {
  const { t } = useI18n();
  const [seekDraft, setSeekDraft] = useState<number | null>(null);
  const resetSig = `${selectedId}|${extBase}|${seekResetTick}`;
  const lastResetSigRef = useRef(resetSig);

  useEffect(() => {
    if (lastResetSigRef.current !== resetSig) {
      lastResetSigRef.current = resetSig;
      setSeekDraft(null);
    }
  }, [resetSig]);

  const sendPlayback = async (action: string, value?: number) => {
    if (!selectedId) return;
    onActionErr('');
    try {
      const next = await compPost<MpvWindowState>(
        `/api/companion/instances/${encodeURIComponent(selectedId)}/playback`,
        { action, value },
      );
      onMpvState(next);
    } catch (e) {
      onActionErr(t('comp.playbackErr', { msg: (e as Error).message }));
    }
  };

  const metricVal = manifest?.statusMetric ? extState[manifest.statusMetric.key] : undefined;
  const safeDuration = Number.isFinite(mpvState.duration) && mpvState.duration > 0 ? mpvState.duration : 0;
  const safeTimePos = Number.isFinite(mpvState.timePos) && mpvState.timePos >= 0 ? mpvState.timePos : 0;
  const displayedTimePos =
    seekDraft !== null ? seekDraft : safeDuration > 0 ? Math.min(safeTimePos, safeDuration) : safeTimePos;
  const safeVol = Number.isFinite(mpvState.volume) ? Math.round(mpvState.volume) : 0;

  return (
    <div
      style={{
        position: 'fixed',
        left: 0,
        right: 0,
        bottom: 0,
        background: 'var(--panel)',
        borderTop: '1px solid var(--border)',
        boxShadow: '0 -4px 16px rgba(0, 0, 0, 0.08)',
        padding: '8px 14px',
        paddingBottom: 'calc(10px + env(safe-area-inset-bottom))',
      }}
    >
      <div style={{ maxWidth: '720px', margin: '0 auto', gap: '8px' }} class="stack">
        <div class="row" style={{ gap: '8px', flexWrap: 'nowrap' }}>
          <span class="small" style={{ fontVariantNumeric: 'tabular-nums', whiteSpace: 'nowrap' }}>
            <strong>{formatTime(displayedTimePos)}</strong>
          </span>
          <input
            type="range"
            aria-label={t('comp.seekBarLabel')}
            min={0}
            max={safeDuration > 0 ? safeDuration : 1}
            step={1}
            disabled={safeDuration <= 0}
            value={safeDuration > 0 ? displayedTimePos : 0}
            onInput={(e) => {
              draggingUntilRef.current = Date.now() + 1500;
              const nextPos = Number((e.target as HTMLInputElement).value);
              if (Number.isFinite(nextPos)) setSeekDraft(nextPos);
            }}
            onChange={(e) => {
              const nextPos = Number((e.target as HTMLInputElement).value);
              if (!Number.isFinite(nextPos)) {
                setSeekDraft(null);
                return;
              }
              setSeekDraft(nextPos);
              void sendPlayback('seek_abs', nextPos).finally(() => setSeekDraft(null));
            }}
            style={{ flex: 1 }}
          />
          <span class="small muted" style={{ fontVariantNumeric: 'tabular-nums', whiteSpace: 'nowrap' }}>
            {formatTime(safeDuration)}
          </span>
        </div>

        <div class="row between" style={{ gap: '8px' }}>
          <div class="row" style={{ gap: '4px', flexWrap: 'nowrap' }}>
            <button
              type="button"
              aria-label={t('comp.volDown')}
              style={{ padding: '4px 9px' }}
              onClick={() => void sendPlayback('volume_delta', -5)}
            >
              −
            </button>
            <span
              class="small muted"
              style={{
                whiteSpace: 'nowrap',
                minWidth: '58px',
                textAlign: 'center',
                fontVariantNumeric: 'tabular-nums',
              }}
            >
              {t('comp.volume', { vol: safeVol })}
            </span>
            <button
              type="button"
              aria-label={t('comp.volUp')}
              style={{ padding: '4px 9px' }}
              onClick={() => void sendPlayback('volume_delta', 5)}
            >
              +
            </button>
            {manifest?.statusMetric && metricVal !== undefined && (
              <span class="small muted" style={{ whiteSpace: 'nowrap', marginLeft: '4px' }}>
                · {manifest.statusMetric.label} {String(metricVal)}
                {manifest.statusMetric.unit || ''}
              </span>
            )}
          </div>
          <div class="row" style={{ gap: '6px' }}>
            <button type="button" onClick={() => void sendPlayback('seek_rel', -5)}>
              -5s
            </button>
            <button type="button" class="primary" onClick={() => void sendPlayback('toggle_pause')}>
              {mpvState.paused ? t('comp.play') : t('comp.pause')}
            </button>
            <button type="button" onClick={() => void sendPlayback('seek_rel', 5)}>
              +5s
            </button>
            {(manifest?.quickActions || []).map((qa) => {
              const on = qa.key ? Boolean(extState[qa.key]) : true;
              return (
                <button
                  type="button"
                  key={qa.actionId}
                  onClick={() => void onExtAction(qa.actionId, qa.value)}
                >
                  {on ? qa.onLabel : qa.offLabel || qa.onLabel}
                </button>
              );
            })}
          </div>
        </div>
      </div>
    </div>
  );
}

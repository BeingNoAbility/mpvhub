import { useState } from 'preact/hooks';
import { isZhLocale, type MessageKey, useI18n } from '../../i18n';
import { handleTabListKeyDown } from '../../shared/types';
import { resolvePresetState, sourceLabelKey, type WorkingUserBinding } from './inputConfHelpers';
import type { CatalogAction, ConflictItem } from './inputConfTypes';
import { KeyRecorderControl } from './KeyRecorderControl';

const CATEGORIES: ReadonlyArray<{ id: string; labelKey: MessageKey }> = [
  { id: 'all', labelKey: 'inputconf.catAll' },
  { id: 'playback', labelKey: 'inputconf.catPlayback' },
  { id: 'volume-mouse', labelKey: 'inputconf.catVolumeMouse' },
  { id: 'subtitles-audio', labelKey: 'inputconf.catSubsAudio' },
  { id: 'window-capture', labelKey: 'inputconf.catWindowCapture' },
];
const CATEGORY_IDS = CATEGORIES.map((c) => c.id);

export interface PresetBindingsListProps {
  catalog: CatalogAction[];
  activeUserRows: WorkingUserBinding[];
  conflictsByKey: Record<string, ConflictItem>;
  query: string;
  isPro: boolean;
  busy: boolean;
  onUpsertPreset: (opts: { draftId: string | null; lineNo: number; key: string; command: string }) => void;
  onResetPreset: (draftIds: string[]) => void;
}

export function PresetBindingsList({
  catalog,
  activeUserRows,
  conflictsByKey,
  query,
  isPro,
  busy,
  onUpsertPreset,
  onResetPreset,
}: PresetBindingsListProps) {
  const { t, locale } = useI18n();
  const isZh = isZhLocale(locale);
  const [category, setCategory] = useState('all');
  const [recordingId, setRecordingId] = useState<string | null>(null);
  const q = query.trim().toLowerCase();

  const filtered = catalog.filter((action) => {
    if (category !== 'all' && action.category !== category) return false;
    if (!q) return true;
    return [
      action.labelEn,
      action.labelZh,
      action.descEn,
      action.descZh,
      action.defaultKey,
      action.command,
    ].some((f) => f.toLowerCase().includes(q));
  });

  return (
    <div class="stack" style={{ gap: '12px' }}>
      <div class="row" role="tablist" style={{ gap: '6px' }}>
        {CATEGORIES.map((c) => (
          <button
            key={c.id}
            type="button"
            role="tab"
            aria-selected={category === c.id ? 'true' : 'false'}
            class={category === c.id ? 'primary' : 'ghost'}
            style={{ padding: '5px 10px', fontSize: '12.5px' }}
            onClick={() => setCategory(c.id)}
            onKeyDown={(e) => handleTabListKeyDown(e, CATEGORY_IDS, category, setCategory)}
          >
            {t(c.labelKey)}
          </button>
        ))}
      </div>

      <div class="stack" style={{ gap: '8px' }}>
        {filtered.map((action) => {
          const st = resolvePresetState(action, activeUserRows, conflictsByKey, catalog);
          const label = isZh ? action.labelZh : action.labelEn;
          const desc = isZh ? action.descZh : action.descEn;
          const winner = st.conflict?.winner;

          return (
            <div key={action.id} class="card ic-row stack" style={{ gap: '8px' }}>
              <div class="row between" style={{ gap: '12px', alignItems: 'flex-start' }}>
                <div class="stack" style={{ gap: '3px', flex: '1 1 250px' }}>
                  <div class="row" style={{ gap: '6px' }}>
                    <strong>{label}</strong>
                    {st.isDisabled && <span class="badge warn">{t('inputconf.presetDisabled')}</span>}
                    {!st.isDisabled && st.isCustomized && (
                      <span class="badge ok">{t('inputconf.presetCustomized')}</span>
                    )}
                    {!st.isDisabled && !st.isCustomized && (
                      <span class="badge">{t('inputconf.srcDefault')}</span>
                    )}
                  </div>
                  <div class="small muted">{desc}</div>
                  {isPro && <code class="small muted">{st.activeCmd}</code>}
                </div>

                <div class="row" style={{ gap: '8px', alignItems: 'flex-start' }}>
                  {action.altCommands && action.altCommands.length > 0 && !st.isDisabled && (
                    <select
                      aria-label={t('inputconf.presetVariantLabel', { label })}
                      style={{ width: 'auto', minWidth: '150px' }}
                      disabled={busy}
                      value={st.activeCmd}
                      onChange={(e) =>
                        onUpsertPreset({
                          draftId: st.primaryDraftId,
                          lineNo: st.primaryLineNo,
                          key: st.activeKey,
                          command: (e.target as HTMLSelectElement).value,
                        })
                      }
                    >
                      {!action.altCommands.some((v) => v.command === st.activeCmd) && (
                        <option value={st.activeCmd}>{st.activeCmd}</option>
                      )}
                      {action.altCommands.map((v) => (
                        <option key={v.command} value={v.command}>
                          {isZh ? v.labelZh : v.labelEn}
                        </option>
                      ))}
                    </select>
                  )}

                  <KeyRecorderControl
                    value={st.activeKey}
                    label={label}
                    disabled={st.isDisabled}
                    busy={busy}
                    allowManualInput={isPro}
                    recording={recordingId === action.id}
                    onRecordingChange={(on) => setRecordingId(on ? action.id : null)}
                    onChange={(nextKey) =>
                      onUpsertPreset({
                        draftId: st.primaryDraftId,
                        lineNo: st.primaryLineNo,
                        key: nextKey,
                        command: st.activeCmd,
                      })
                    }
                  />

                  <button
                    type="button"
                    class="ghost small"
                    disabled={busy}
                    onClick={() =>
                      st.isDisabled
                        ? onResetPreset(st.matchedDraftIds)
                        : onUpsertPreset({
                            draftId: st.primaryDraftId,
                            lineNo: st.primaryLineNo,
                            key: action.defaultKey,
                            command: 'ignore',
                          })
                    }
                  >
                    {st.isDisabled ? t('inputconf.presetEnableBtn') : t('inputconf.presetDisableBtn')}
                  </button>

                  {st.matchedDraftIds.length > 0 && (
                    <button
                      type="button"
                      class="ghost small"
                      disabled={busy}
                      onClick={() => onResetPreset(st.matchedDraftIds)}
                    >
                      {t('inputconf.presetResetBtn')}
                    </button>
                  )}
                </div>
              </div>

              {winner && (
                <div class="row small" style={{ gap: '6px' }}>
                  <span class={winner.source === 'user-input-conf' ? 'badge ok' : 'badge warn'}>
                    {t('inputconf.conflictWinner', {
                      owner: winner.owner,
                      source: t(sourceLabelKey(winner.source)),
                    })}
                  </span>
                </div>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}

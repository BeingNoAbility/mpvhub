import { useI18n } from '../../i18n';
import * as T from '../../shared/types';
import { DiffView } from '../DiffView';
import { KeyRecorderControl } from '../inputconf/KeyRecorderControl';
import { useUiMode } from '../uiMode';
import * as S from './storeHelpers';

export type KbDraftMap = Record<string, { key: string; disabled: boolean }>;

function ShortcutBindingRow(p: {
  binding: S.ResolvedPluginBinding;
  allBindings: S.ResolvedPluginBinding[];
  draft: KbDraftMap;
  occupied?: S.KeybindingsResponse['occupied'];
  recordingCmd: string | null;
  pkgById: Record<string, S.PackageManifest>;
  busy: boolean;
  onSet: (cmd: string, next: { key: string; disabled: boolean }) => void;
  onRecord: (cmd: string | null) => void;
}) {
  const { locale, t } = useI18n();
  const { isPro } = useUiMode();
  const b = p.binding;
  const d = p.draft[b.command] || { key: b.effectiveKey || b.defaultKey, disabled: b.disabled };
  const isRec = p.recordingCmd === b.command;
  const nk = d.disabled ? '' : T.normalizeKeyToken(d.key);
  const extHits = nk ? p.occupied?.[nk] || [] : [];
  const intraHits = nk
    ? p.allBindings.filter(
        (o) =>
          o.command !== b.command &&
          !p.draft[o.command]?.disabled &&
          T.normalizeKeyToken(p.draft[o.command]?.key || o.defaultKey) === nk,
      )
    : [];
  const isCustom = d.disabled || T.normalizeKeyToken(d.key) !== T.normalizeKeyToken(b.defaultKey);
  const label = S.cleanBindingLabel(b, locale);

  return (
    <div class="stack" style={{ padding: '10px 0', borderBottom: '1px solid var(--border)', gap: '6px' }}>
      <div class="row between" style={{ gap: '10px', flexWrap: 'wrap', alignItems: 'flex-start' }}>
        <div class="stack" style={{ gap: '3px', flex: '1 1 240px' }}>
          <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
            <strong>{label}</strong>
            {b.mode === 'hold' && <span class="badge ok">{t('store.kbHoldBadge')}</span>}
            {d.disabled && <span class="badge warn">{t('store.kbDisabledBadge')}</span>}
            {!d.disabled && isCustom && <span class="badge">{t('store.kbCustomBadge')}</span>}
          </div>
          {isPro && <code class="small muted">{b.command}</code>}
        </div>
        <div class="row" style={{ gap: '6px', flexWrap: 'wrap', alignItems: 'flex-start' }}>
          <KeyRecorderControl
            value={d.disabled ? '' : d.key}
            label={label}
            disabled={d.disabled}
            busy={p.busy}
            allowManualInput={isPro}
            recording={isRec}
            onRecordingChange={(on) => p.onRecord(on ? b.command : null)}
            onChange={(key) => p.onSet(b.command, { key, disabled: false })}
          />
          <button
            type="button"
            disabled={p.busy}
            onClick={() => p.onSet(b.command, { key: d.key || b.defaultKey, disabled: !d.disabled })}
          >
            {d.disabled ? t('store.kbEnable') : t('store.kbDisable')}
          </button>
          {isCustom && (
            <button
              type="button"
              disabled={p.busy}
              onClick={() => p.onSet(b.command, { key: b.defaultKey, disabled: false })}
            >
              {t('store.kbReset')}
            </button>
          )}
        </div>
      </div>
      {(extHits.length > 0 || intraHits.length > 0) && (
        <div class="banner err small" role="alert" style={{ padding: '6px 10px' }}>
          {extHits.map((c, idx) => {
            const ownerPkg = !isPro ? p.pkgById[c.owner] : undefined;
            return (
              <div key={`e-${idx}`}>
                {c.source === 'user-input-conf'
                  ? t('store.kbConflictUser', { cmd: c.command || '' })
                  : t('store.kbConflictPlugin', {
                      owner: ownerPkg ? S.pickPkgText(ownerPkg, locale).name : c.owner,
                    })}
              </div>
            );
          })}
          {intraHits.map((o) => (
            <div key={`i-${o.command}`}>
              {t('store.kbConflictPlugin', { owner: S.cleanBindingLabel(o, locale) })}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

export function ShortcutsTab(p: {
  kb: S.KeybindingsResponse;
  draft: KbDraftMap;
  recordingCmd: string | null;
  previewDiff: string | null;
  pkgById: Record<string, S.PackageManifest>;
  busy: boolean;
  onSet: (cmd: string, next: { key: string; disabled: boolean }) => void;
  onRecord: (cmd: string | null) => void;
  onSubmit: (dryRun: boolean, resetAll?: boolean) => void;
}) {
  const { t } = useI18n();
  const { isPro } = useUiMode();
  const bindings = p.kb.bindings || [];

  return (
    <div class="stack">
      {bindings.length === 0 ? (
        <div class="small muted">{t('store.kbEmpty')}</div>
      ) : (
        bindings.map((b) => (
          <ShortcutBindingRow
            key={b.command}
            binding={b}
            allBindings={bindings}
            draft={p.draft}
            occupied={p.kb.occupied}
            recordingCmd={p.recordingCmd}
            pkgById={p.pkgById}
            busy={p.busy}
            onSet={p.onSet}
            onRecord={p.onRecord}
          />
        ))
      )}

      {p.previewDiff !== null &&
        (isPro ? (
          <DiffView diff={p.previewDiff || ''} title={t('store.modalInputDiff')} />
        ) : (
          <details class="disclosure">
            <summary>▸ {t('mpvconf.showRawDiff')}</summary>
            <div style={{ marginTop: '8px' }}>
              <DiffView diff={p.previewDiff || ''} title={t('store.modalInputDiff')} />
            </div>
          </details>
        ))}

      <div class="row between" style={{ paddingTop: '6px' }}>
        <span class="small muted">{t('store.kbFooterHint')}</span>
        <div class="row">
          <button type="button" disabled={p.busy} onClick={() => p.onSubmit(false, true)}>
            {t('store.kbResetAll')}
          </button>
          <button
            type="button"
            class="primary"
            disabled={p.busy}
            onClick={() => p.onSubmit(p.previewDiff === null)}
          >
            {p.previewDiff === null ? t('store.kbSavePreview') : t('store.kbSaveConfirm')}
          </button>
        </div>
      </div>
    </div>
  );
}

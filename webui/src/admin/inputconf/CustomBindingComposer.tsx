import { useState } from 'preact/hooks';
import { useI18n } from '../../i18n';
import { resolveTargetLabel } from './inputConfHelpers';
import type { PluginBindingTarget } from './inputConfTypes';
import { KeyRecorderControl } from './KeyRecorderControl';

export interface CustomBindingComposerProps {
  pluginTargets: PluginBindingTarget[];
  isPro: boolean;
  busy: boolean;
  recording: boolean;
  onRecordingChange: (next: boolean) => void;
  onAddBinding: (item: { key: string; command: string; section: string; comment: string }) => void;
}

export function CustomBindingComposer({
  pluginTargets,
  isPro,
  busy,
  recording,
  onRecordingChange,
  onAddBinding,
}: CustomBindingComposerProps) {
  const { t, locale } = useI18n();
  const [form, setForm] = useState({ key: '', command: '', section: '', comment: '', targetIdx: '' });
  const selectedTarget = form.targetIdx !== '' ? pluginTargets[Number(form.targetIdx)] || null : null;
  const setField = (patch: Partial<typeof form>) => setForm((prev) => ({ ...prev, ...patch }));

  const submitAdd = () => {
    if (!form.key.trim() || !form.command.trim()) return;
    onAddBinding({
      key: form.key.trim(),
      command: form.command.trim(),
      section: form.section.trim(),
      comment: form.comment.trim(),
    });
    setForm({ key: '', command: '', section: '', comment: '', targetIdx: '' });
  };

  return (
    <div class="card inset stack" style={{ gap: '10px', padding: '14px' }}>
      <strong>{t('inputconf.composerTitle')}</strong>
      {pluginTargets.length > 0 && (
        <div class="stack" style={{ gap: '4px' }}>
          <label htmlFor="ic-target-picker" class="small muted">
            {t('inputconf.composerTargetPicker')}
          </label>
          <select
            id="ic-target-picker"
            disabled={busy}
            value={form.targetIdx}
            onChange={(e) => {
              const idx = (e.target as HTMLSelectElement).value;
              const target = idx !== '' ? pluginTargets[Number(idx)] : null;
              setField({
                targetIdx: idx,
                ...(target
                  ? { command: target.command, key: form.key.trim() ? form.key : target.defaultKey || '' }
                  : {}),
              });
            }}
          >
            <option value="">{t('inputconf.composerTargetNone')}</option>
            {pluginTargets.map((target, idx) => (
              <option key={`${target.command}-${idx}`} value={String(idx)}>
                {resolveTargetLabel(target, locale)}
                {target.mode === 'hold' ? ` [${t('store.kbHoldBadge')}]` : ''} — {target.command}
              </option>
            ))}
          </select>
          {selectedTarget?.mode === 'hold' && (
            <div class="banner info small" role="status" style={{ padding: '6px 10px' }}>
              {t('inputconf.composerHoldHint')}
            </div>
          )}
        </div>
      )}

      <div class="ic-composer-grid">
        <div class="stack" style={{ gap: '4px' }}>
          <span class="small muted">{t('inputconf.composerKey')}</span>
          <KeyRecorderControl
            value={form.key}
            label={t('inputconf.composerKey')}
            busy={busy}
            allowManualInput={isPro}
            recording={recording}
            onRecordingChange={onRecordingChange}
            inputId="ic-composer-key"
            onChange={(key) => setField({ key })}
          />
        </div>
        <div class="stack" style={{ gap: '4px' }}>
          <label htmlFor="ic-composer-cmd" class="small muted">
            {t('inputconf.composerCommand')}
          </label>
          <input
            id="ic-composer-cmd"
            type="text"
            disabled={busy}
            placeholder={t('inputconf.composerCommandPlaceholder')}
            value={form.command}
            onInput={(e) => setField({ command: (e.target as HTMLInputElement).value })}
          />
        </div>
        {isPro && (
          <>
            <div class="stack" style={{ gap: '4px' }}>
              <label htmlFor="ic-composer-sec" class="small muted">
                {t('inputconf.composerSection')}
              </label>
              <input
                id="ic-composer-sec"
                type="text"
                disabled={busy}
                placeholder="default"
                value={form.section}
                onInput={(e) => setField({ section: (e.target as HTMLInputElement).value })}
              />
            </div>
            <div class="stack" style={{ gap: '4px' }}>
              <label htmlFor="ic-composer-cmt" class="small muted">
                {t('inputconf.composerComment')}
              </label>
              <input
                id="ic-composer-cmt"
                type="text"
                disabled={busy}
                placeholder="# ..."
                value={form.comment}
                onInput={(e) => setField({ comment: (e.target as HTMLInputElement).value })}
              />
            </div>
          </>
        )}
      </div>

      <div class="row">
        <button
          type="button"
          class="primary"
          disabled={busy || !form.key.trim() || !form.command.trim()}
          onClick={submitAdd}
        >
          {t('inputconf.composerAddBtn')}
        </button>
      </div>
    </div>
  );
}

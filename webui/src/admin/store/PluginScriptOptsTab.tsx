import { useState } from 'preact/hooks';
import { useI18n } from '../../i18n';
import { FormRenderer } from '../../shared/FormRenderer';
import type * as T from '../../shared/types';
import { DiffView } from '../DiffView';
import { useUiMode } from '../uiMode';
import type { OptConflictState } from './StoreInstalledTab';
import * as S from './storeHelpers';

export interface OptEditorState {
  draft: Record<string, string>;
  saved: Record<string, string>;
  clearSecrets: Record<string, boolean>;
  conflict: OptConflictState | null;
}

export function makeOptState(form: S.ScriptOptsForm): OptEditorState {
  const draft = S.buildOptDraft(form);
  return { draft, saved: { ...draft }, clearSecrets: {}, conflict: null };
}

export function ScriptOptsTab(p: {
  form: S.ScriptOptsForm;
  state: OptEditorState;
  occupied?: S.KeybindingsResponse['occupied'];
  busy: boolean;
  onDraft: (k: string, v: string) => void;
  onClearSecret: (k: string, next: boolean) => void;
  onRawAdd: (k: string, v: string) => void;
  onReload: () => void;
  onSave: (overrideRev?: T.FileRevision) => void;
}) {
  const { t } = useI18n();
  const { isPro } = useUiMode();
  const [newKey, setNewKey] = useState('');
  const [newVal, setNewVal] = useState('');

  const addRaw = () => {
    const k = newKey.trim();
    if (!k) return;
    p.onRawAdd(k, newVal.trim());
    setNewKey('');
    setNewVal('');
  };

  return (
    <>
      {p.state.conflict && (
        <div class="banner err stack" role="alert">
          <div>
            <strong>{t('store.optCasTitle')}</strong>: {t('store.optCasSub')}
          </div>
          {p.state.conflict.secretsRedacted ? (
            <div class="small">{t('store.optCasRedacted')}</div>
          ) : (
            <DiffView diff={p.state.conflict.diskDiff} title={t('store.optCasDiff')} />
          )}
          <div class="row">
            <button type="button" onClick={p.onReload}>
              {t('store.optCasReload')}
            </button>
            <button type="button" class="primary" onClick={() => p.onSave(p.state.conflict?.actualRevision)}>
              {t('store.optCasForce')}
            </button>
          </div>
        </div>
      )}

      <FormRenderer
        fields={p.form.fields || []}
        groups={p.form.groups || []}
        values={p.state.draft}
        valueMode="string"
        layout="rows"
        isPro={isPro}
        clearSecrets={p.state.clearSecrets}
        occupiedKeys={p.occupied}
        onChange={(f, nextVal) => p.onDraft(f.key, String(nextVal ?? ''))}
        onToggleClearSecret={p.onClearSecret}
      />

      {isPro && (
        <div class="row" style={{ paddingTop: '6px' }}>
          <input
            type="text"
            aria-label={t('store.optRawKeyPlaceholder')}
            placeholder={t('store.optRawKeyPlaceholder')}
            value={newKey}
            onInput={(e) => setNewKey((e.target as HTMLInputElement).value)}
            style={{ maxWidth: '220px' }}
          />
          <input
            type="text"
            aria-label={t('store.optRawValPlaceholder')}
            placeholder={t('store.optRawValPlaceholder')}
            value={newVal}
            onInput={(e) => setNewVal((e.target as HTMLInputElement).value)}
            style={{ maxWidth: '220px' }}
          />
          <button type="button" onClick={addRaw}>
            {t('store.optRawAdd')}
          </button>
        </div>
      )}

      <div class="row between">
        <span class="small muted">{t('store.optFooterHint')}</span>
        <button type="button" class="primary" disabled={p.busy} onClick={() => p.onSave()}>
          {isPro ? t('store.optSaveBtn') : t('store.simpleOptSaveBtn')}
        </button>
      </div>
    </>
  );
}

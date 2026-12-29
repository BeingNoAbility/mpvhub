import { useState } from 'preact/hooks';
import { useI18n } from '../../i18n';
import { adminPost } from '../api';

export interface TapConfig {
  id: string;
  name: string;
  indexUrl: string;
  mirrors?: string[];
  publicKeys?: Array<{ keyId: string; publicKeyHex: string; notAfter?: number; revoked?: boolean }>;
  allowUnsigned?: boolean;
  official?: boolean;
}

export interface StoreTapsTabProps {
  taps: TapConfig[];
  tapId: string;
  busy: boolean;
  onBusyChange: (busy: boolean) => void;
  onError: (msg: string) => void;
  onOk: (msg: string) => void;
  onSwitchTap: (id: string) => void;
  onReloadIndex: (targetTap: string) => Promise<void>;
}

const EMPTY_TAP_FORM = {
  id: '',
  name: '',
  indexUrl: '',
  keyId: '',
  publicKeyHex: '',
  allowUnsigned: false,
};

export function StoreTapsTab(p: StoreTapsTabProps) {
  const { t } = useI18n();
  const [tapForm, setTapForm] = useState(EMPTY_TAP_FORM);

  const addTap = async () => {
    p.onBusyChange(true);
    p.onError('');
    p.onOk('');
    try {
      const publicKeys =
        tapForm.keyId.trim() && tapForm.publicKeyHex.trim()
          ? [{ keyId: tapForm.keyId.trim(), publicKeyHex: tapForm.publicKeyHex.trim() }]
          : [];
      await adminPost('/api/admin/store/taps', {
        action: 'add',
        tap: {
          id: tapForm.id.trim(),
          name: tapForm.name.trim() || tapForm.id.trim(),
          indexUrl: tapForm.indexUrl.trim(),
          publicKeys,
          allowUnsigned: tapForm.allowUnsigned,
        },
      });
      p.onOk(t('store.tapAdded', { id: tapForm.id.trim() }));
      setTapForm(EMPTY_TAP_FORM);
      await p.onReloadIndex(p.tapId);
    } catch (e) {
      p.onError((e as Error).message || t('store.tapAddErr'));
    } finally {
      p.onBusyChange(false);
    }
  };

  const removeTap = async (id: string) => {
    p.onBusyChange(true);
    p.onError('');
    try {
      await adminPost('/api/admin/store/taps', { action: 'remove', id });
      const nextTap = p.tapId === id ? 'official' : p.tapId;
      if (p.tapId === id) p.onSwitchTap('official');
      await p.onReloadIndex(nextTap);
    } catch (e) {
      p.onError((e as Error).message || t('store.tapRemoveErr'));
    } finally {
      p.onBusyChange(false);
    }
  };

  return (
    <div class="stack" role="tabpanel">
      <div class="card stack">
        <h3 style={{ margin: 0 }}>{t('store.tapsHeading')}</h3>
        {p.taps.map((tapItem) => (
          <div key={tapItem.id} class="card inset row between">
            <div>
              <div class="row">
                <strong>{tapItem.name}</strong>
                <code class="small muted">{tapItem.id}</code>
                {tapItem.official && <span class="badge ok">{t('store.tapOfficial')}</span>}
                {tapItem.allowUnsigned && <span class="badge warn">{t('store.tapUnsigned')}</span>}
                {tapItem.publicKeys && tapItem.publicKeys.length > 0 && (
                  <span class="badge ok">{t('store.tapKeys', { count: tapItem.publicKeys.length })}</span>
                )}
              </div>
              <div class="small muted">{tapItem.indexUrl}</div>
            </div>
            {!tapItem.official && (
              <button
                type="button"
                class="danger"
                disabled={p.busy}
                onClick={() => void removeTap(tapItem.id)}
              >
                {t('store.tapRemove')}
              </button>
            )}
          </div>
        ))}
      </div>

      <div class="card stack">
        <h3 style={{ margin: 0 }}>{t('store.tapAddHeading')}</h3>
        <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '10px' }}>
          <input
            type="text"
            aria-label={t('store.tapIdPlaceholder')}
            placeholder={t('store.tapIdPlaceholder')}
            value={tapForm.id}
            onInput={(e) => setTapForm({ ...tapForm, id: (e.target as HTMLInputElement).value })}
          />
          <input
            type="text"
            aria-label={t('store.tapNamePlaceholder')}
            placeholder={t('store.tapNamePlaceholder')}
            value={tapForm.name}
            onInput={(e) => setTapForm({ ...tapForm, name: (e.target as HTMLInputElement).value })}
          />
          <input
            type="text"
            aria-label={t('store.tapUrlPlaceholder')}
            placeholder={t('store.tapUrlPlaceholder')}
            style={{ gridColumn: '1 / -1' }}
            value={tapForm.indexUrl}
            onInput={(e) => setTapForm({ ...tapForm, indexUrl: (e.target as HTMLInputElement).value })}
          />
          <input
            type="text"
            aria-label={t('store.tapKeyIdPlaceholder')}
            placeholder={t('store.tapKeyIdPlaceholder')}
            value={tapForm.keyId}
            onInput={(e) => setTapForm({ ...tapForm, keyId: (e.target as HTMLInputElement).value })}
          />
          <input
            type="text"
            aria-label={t('store.tapPubHexPlaceholder')}
            placeholder={t('store.tapPubHexPlaceholder')}
            value={tapForm.publicKeyHex}
            onInput={(e) => setTapForm({ ...tapForm, publicKeyHex: (e.target as HTMLInputElement).value })}
          />
        </div>
        <label class="row small" style={{ cursor: 'pointer' }}>
          <input
            type="checkbox"
            checked={tapForm.allowUnsigned}
            onChange={(e) =>
              setTapForm({ ...tapForm, allowUnsigned: (e.target as HTMLInputElement).checked })
            }
          />
          <span>{t('store.tapAllowUnsigned')}</span>
        </label>
        <div class="row">
          <button
            type="button"
            class="primary"
            disabled={p.busy || !tapForm.id.trim() || !tapForm.indexUrl.trim()}
            onClick={() => void addTap()}
          >
            {t('store.tapAddBtn')}
          </button>
        </div>
      </div>
    </div>
  );
}

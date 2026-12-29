import { useI18n } from '../../i18n';
import { formatMpvKeyDisplay, normalizeKeyToken } from '../../shared/mpvKeys';
import { resolveManagedKey } from './inputConfHelpers';
import type { ConflictItem, HostBridgeBinding, ManagedBindingItem } from './inputConfTypes';

export interface PluginAndBridgeBindingsProps {
  managedBindings: ManagedBindingItem[];
  scriptOptBindings: ManagedBindingItem[];
  hostBridgeBinding?: HostBridgeBinding | null;
  conflictsByKey: Record<string, ConflictItem>;
  busy: boolean;
  onOpenStorePkg?: (pkgId: string, tab: 'ext' | 'settings' | 'shortcuts') => void;
  onOpenSettings?: () => void;
}

export function PluginAndBridgeBindings({
  managedBindings,
  scriptOptBindings,
  hostBridgeBinding,
  conflictsByKey,
  busy,
  onOpenStorePkg,
  onOpenSettings,
}: PluginAndBridgeBindingsProps) {
  const { t } = useI18n();
  const bridgeKey =
    hostBridgeBinding?.openKey || hostBridgeBinding?.key || hostBridgeBinding?.defaultKey || 'Ctrl+,';
  const bridgeConflict = hostBridgeBinding?.installed
    ? conflictsByKey[`|${normalizeKeyToken(bridgeKey)}`]
    : undefined;

  return (
    <>
      <section class="card stack" aria-labelledby="ic-managed-title" style={{ gap: '10px' }}>
        <div class="stack" style={{ gap: '3px' }}>
          <h3 id="ic-managed-title" style={{ margin: 0 }}>
            {t('inputconf.managedSectionTitle', { count: managedBindings.length })}
          </h3>
          <div class="small muted">{t('inputconf.managedSectionHint')}</div>
        </div>
        {managedBindings.length === 0 ? (
          <div class="small muted">{t('inputconf.managedEmpty')}</div>
        ) : (
          managedBindings.map((b, idx) => {
            const key = resolveManagedKey(b);
            const pluginId = b.pluginId || b.owner || '';
            const conflict = conflictsByKey[`${b.section || ''}|${b.normKey || normalizeKeyToken(key)}`];
            return (
              <div
                key={`${pluginId}-${b.command}-${idx}`}
                class="card inset ic-row row between"
                style={{ gap: '10px' }}
              >
                <div class="stack" style={{ gap: '4px', flex: '1 1 240px', minWidth: 0 }}>
                  <div class="row" style={{ gap: '6px' }}>
                    <strong>{pluginId}</strong>
                    <code class="badge key-pill">{b.disabled ? '—' : formatMpvKeyDisplay(key)}</code>
                    {b.mode === 'hold' && <span class="badge ok">{t('store.kbHoldBadge')}</span>}
                    {b.disabled && <span class="badge warn">{t('store.kbDisabledBadge')}</span>}
                    {b.overridden && <span class="badge accent">{t('store.kbCustomBadge')}</span>}
                  </div>
                  <code class="small muted" style={{ wordBreak: 'break-all' }}>
                    {b.command}
                  </code>
                  {conflict && conflict.winner.owner !== pluginId && (
                    <span class="badge warn" style={{ alignSelf: 'flex-start' }}>
                      {t('inputconf.conflictShadowed', { owner: conflict.winner.owner })}
                    </span>
                  )}
                </div>
                {pluginId && onOpenStorePkg && (
                  <button type="button" disabled={busy} onClick={() => onOpenStorePkg(pluginId, 'shortcuts')}>
                    {t('inputconf.editPluginShortcutBtn')}
                  </button>
                )}
              </div>
            );
          })
        )}
      </section>

      <section class="card stack" aria-labelledby="ic-weak-title" style={{ gap: '10px' }}>
        <div class="stack" style={{ gap: '3px' }}>
          <h3 id="ic-weak-title" style={{ margin: 0 }}>
            {t('inputconf.weakSectionTitle')}
          </h3>
          <div class="small muted">{t('inputconf.weakPrecedenceHint')}</div>
        </div>

        {scriptOptBindings.map((b, idx) => {
          const key = resolveManagedKey(b);
          const pluginId = b.pluginId || b.owner || '';
          const conflict = conflictsByKey[`|${normalizeKeyToken(key)}`];
          return (
            <div
              key={`opt-${pluginId}-${b.optionKey || idx}`}
              class="card inset ic-row row between"
              style={{ gap: '10px' }}
            >
              <div class="stack" style={{ gap: '3px', flex: '1 1 240px' }}>
                <div class="row" style={{ gap: '6px' }}>
                  <strong>{pluginId}</strong>
                  <span class="badge">{t('inputconf.srcPluginScriptOpt')}</span>
                  <code class="badge key-pill">{b.disabled ? '—' : formatMpvKeyDisplay(key)}</code>
                </div>
                <div class="small muted">
                  <code>{b.optionKey || b.command}</code>
                </div>
                {conflict && conflict.winner.source !== 'plugin-script-opt' && (
                  <span class="badge warn" style={{ alignSelf: 'flex-start' }}>
                    {t('inputconf.conflictShadowed', { owner: conflict.winner.owner })}
                  </span>
                )}
              </div>
              {pluginId && onOpenStorePkg && (
                <button type="button" disabled={busy} onClick={() => onOpenStorePkg(pluginId, 'settings')}>
                  {t('inputconf.openPluginSettingsBtn')}
                </button>
              )}
            </div>
          );
        })}

        <div class="card inset ic-row row between" style={{ gap: '10px' }}>
          <div class="stack" style={{ gap: '3px', flex: '1 1 240px' }}>
            <div class="row" style={{ gap: '6px' }}>
              <strong>{t('inputconf.bridgeLabel')}</strong>
              <span class="badge">{t('inputconf.srcHostBridge')}</span>
              {hostBridgeBinding?.installed && (
                <code class="badge key-pill">{formatMpvKeyDisplay(bridgeKey)}</code>
              )}
            </div>
            <div class="small muted">
              {hostBridgeBinding?.installed
                ? hostBridgeBinding.command || 'script-message mpvhub-open'
                : t('inputconf.bridgeNotInstalled')}
            </div>
            {bridgeConflict && bridgeConflict.winner.source !== 'host-bridge' && (
              <span class="badge warn" style={{ alignSelf: 'flex-start' }}>
                {t('inputconf.conflictShadowed', { owner: bridgeConflict.winner.owner })}
              </span>
            )}
          </div>
          {onOpenSettings && (
            <button type="button" disabled={busy} onClick={onOpenSettings}>
              {t('inputconf.openBridgeSettingsBtn')}
            </button>
          )}
        </div>
      </section>
    </>
  );
}

import { useEffect, useState } from 'preact/hooks';
import { LocaleSwitcher, pickLocalizedField, useI18n } from '../i18n';
import { ThemeSwitcher } from '../shared/theme';
import {
  type CompanionExtensionDecl,
  type CompanionPublicInstance,
  handleTabListKeyDown,
  pickExtDisplayName,
  pickShaderPackageName,
} from '../shared/types';
import { type CompanionShaderPackage, compGet, compPost } from './api';
import type { CompanionManifest, ManifestTab } from './companionTypes';

export interface CompanionHeaderProps {
  instances: CompanionPublicInstance[];
  selectedId: string;
  offlineReading: boolean;
  hasSelectedEntry: boolean;
  instanceExts: CompanionExtensionDecl[];
  activeExt: CompanionExtensionDecl | null;
  manifest: CompanionManifest | null;
  activeTabId: string;
  sseErr: string;
  actionErr: string;
  actionMsg: string;
  onSelectWindow: (instanceId: string) => void;
  onSelectExt: (pluginId: string) => void;
  onSwitchTab: (tab: ManifestTab) => void;
  onReconnectSse: () => void;
  onSetActionErr: (msg: string) => void;
  onSetActionMsg: (msg: string) => void;
  onSwitchActiveOffline: () => void;
}

export function CompanionHeader({
  instances,
  selectedId,
  offlineReading,
  hasSelectedEntry,
  instanceExts,
  activeExt,
  manifest,
  activeTabId,
  sseErr,
  actionErr,
  actionMsg,
  onSelectWindow,
  onSelectExt,
  onSwitchTab,
  onReconnectSse,
  onSetActionErr,
  onSetActionMsg,
  onSwitchActiveOffline,
}: CompanionHeaderProps) {
  const { locale, t } = useI18n();
  const [shaderPkgs, setShaderPkgs] = useState<CompanionShaderPackage[]>([]);
  const [shadersOpen, setShadersOpen] = useState(false);

  // Load installed shader packs for native Picture Shader Preset hot-switching on this window
  useEffect(() => {
    if (!selectedId || offlineReading) {
      setShaderPkgs([]);
      return;
    }
    let alive = true;
    void compGet<{ packages: CompanionShaderPackage[] }>(
      `/api/companion/instances/${encodeURIComponent(selectedId)}/shaders`,
    )
      .then((res) => {
        if (alive) setShaderPkgs(res.packages || []);
      })
      .catch(() => {
        if (alive) setShaderPkgs([]);
      });
    return () => {
      alive = false;
    };
  }, [selectedId, offlineReading]);

  const switchPictureShader = async (packageId: string, presetId: string) => {
    if (!selectedId || offlineReading) return;
    onSetActionErr('');
    try {
      const res = await compPost<{ ok: boolean; packages: CompanionShaderPackage[] }>(
        `/api/companion/instances/${encodeURIComponent(selectedId)}/shaders`,
        { packageId, presetId },
      );
      setShaderPkgs(res.packages || []);
      onSetActionMsg(t('comp.pictureShaderUpdated'));
    } catch (e) {
      onSetActionErr((e as Error).message);
    }
  };

  return (
    <>
      {/* Compact 2-row header: Row 1 status/count + controls; Row 2 wrapped window pills */}
      <div class="stack" style={{ gap: '8px' }}>
        <div class="row between" style={{ gap: '6px' }}>
          <div class="row" style={{ gap: '6px', minWidth: 0 }}>
            {instances.length === 0 ? (
              <span class="badge">{t('comp.noWindows')}</span>
            ) : (
              <span class="badge ok">
                <span class="live-dot" style={{ marginLeft: 0 }} aria-hidden="true" />
                <span>
                  {instances.length > 1
                    ? t('comp.windowCount', { count: instances.length })
                    : t('comp.windowConnected')}
                </span>
              </span>
            )}
          </div>
          <div class="row" style={{ gap: '6px', flexWrap: 'nowrap', marginLeft: 'auto' }}>
            {shaderPkgs.length > 0 && !hasSelectedEntry && !offlineReading && (
              <button
                type="button"
                aria-expanded={shadersOpen ? 'true' : 'false'}
                aria-controls="comp-shaders-panel"
                class={shadersOpen ? 'primary' : ''}
                style={{ padding: '4px 8px', fontSize: '12px', whiteSpace: 'nowrap' }}
                onClick={() => setShadersOpen((v) => !v)}
              >
                {t('comp.pictureShaders')}
              </button>
            )}
            <ThemeSwitcher compact />
            <LocaleSwitcher compact />
          </div>
        </div>

        {instances.length > 0 && (
          <fieldset
            aria-label={t('comp.windowsLabel')}
            style={{ display: 'flex', flexWrap: 'wrap', gap: '6px', width: '100%' }}
          >
            {instances.map((inst) => (
              <button
                key={inst.instanceId}
                type="button"
                aria-pressed={selectedId === inst.instanceId && !offlineReading ? 'true' : 'false'}
                class={selectedId === inst.instanceId && !offlineReading ? 'primary' : ''}
                title={inst.displayName}
                style={{
                  minWidth: 0,
                  maxWidth: '100%',
                  flex: instances.length === 1 ? '1 1 100%' : '0 1 auto',
                  justifyContent: instances.length === 1 ? 'flex-start' : 'center',
                }}
                onClick={() => onSelectWindow(inst.instanceId)}
              >
                <span
                  style={{ minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
                >
                  {inst.displayName}
                </span>
              </button>
            ))}
          </fieldset>
        )}
      </div>

      {/* Host-owned Native Picture Shaders live preset hot-switch card */}
      {shadersOpen && shaderPkgs.length > 0 && !hasSelectedEntry && !offlineReading && (
        <section
          id="comp-shaders-panel"
          aria-label={t('comp.pictureShaders')}
          class="card stack"
          style={{ gap: '8px' }}
        >
          <div class="row between">
            <strong class="small">{t('comp.pictureShaders')}</strong>
            <button type="button" class="small" onClick={() => setShadersOpen(false)}>
              {t('common.close')}
            </button>
          </div>
          {shaderPkgs.map((sp) => {
            const pkgLabel = pickShaderPackageName(sp, locale);
            const choices: Array<{ id: string; label: string }> = [
              { id: 'off', label: t('store.shaderOff') },
              ...(sp.hasPresets && sp.presets?.length
                ? sp.presets.map((p) => ({
                    id: p.id,
                    label: pickLocalizedField(p.label, p.l10n, 'label', locale),
                  }))
                : [{ id: 'default', label: t('store.shaderDefault') }]),
            ];
            return (
              <div
                key={sp.packageId}
                class="stack"
                style={{ gap: '6px', paddingTop: '6px', borderTop: '1px solid var(--border)' }}
              >
                <div class="row between small">
                  <strong>{pkgLabel}</strong>
                  {sp.hasWhen && <span class="badge">{t('store.shaderAutoRes')}</span>}
                </div>
                {choices.length <= 4 ? (
                  <fieldset class="seg-group full" aria-label={pkgLabel}>
                    {choices.map((c) => (
                      <button
                        key={c.id}
                        type="button"
                        aria-pressed={sp.activePreset === c.id ? 'true' : 'false'}
                        class={`seg-btn ${sp.activePreset === c.id ? 'active' : ''}`}
                        style={{ flex: 1, fontSize: '12px', padding: '5px 6px' }}
                        onClick={() => void switchPictureShader(sp.packageId, c.id)}
                      >
                        {c.label}
                      </button>
                    ))}
                  </fieldset>
                ) : (
                  <select
                    aria-label={pkgLabel}
                    value={sp.activePreset}
                    onChange={(e) =>
                      void switchPictureShader(sp.packageId, (e.target as HTMLSelectElement).value)
                    }
                  >
                    {choices.map((c) => (
                      <option key={c.id} value={c.id}>
                        {c.label}
                      </option>
                    ))}
                  </select>
                )}
              </div>
            );
          })}
        </section>
      )}

      {/* Multi-extension selector */}
      {instanceExts.length > 1 && !hasSelectedEntry && (
        <fieldset class="row small" aria-label={t('comp.extLabel')} style={{ gap: '6px', overflowX: 'auto' }}>
          <span class="muted">{t('comp.extLabel')}</span>
          {instanceExts.map((ext) => (
            <button
              key={ext.pluginId}
              type="button"
              aria-pressed={activeExt?.pluginId === ext.pluginId ? 'true' : 'false'}
              class={activeExt?.pluginId === ext.pluginId ? 'primary' : ''}
              onClick={() => onSelectExt(ext.pluginId)}
            >
              {pickExtDisplayName(ext, locale)}
            </button>
          ))}
        </fieldset>
      )}

      {sseErr && (
        <div class="banner err row between small" role="alert">
          <span>{sseErr}</span>
          <button type="button" onClick={onReconnectSse}>
            {t('comp.retryConnect')}
          </button>
        </div>
      )}
      {actionErr && (
        <div class="banner err row between small" role="alert">
          <span>{actionErr}</span>
          <button type="button" onClick={() => onSetActionErr('')}>
            {t('common.close')}
          </button>
        </div>
      )}
      {actionMsg && (
        <div class="banner ok row between small" role="status" aria-live="polite">
          <span>{actionMsg}</span>
          <button type="button" onClick={() => onSetActionMsg('')}>
            {t('common.close')}
          </button>
        </div>
      )}
      {offlineReading && (
        <div class="banner row between small" role="status" aria-live="polite">
          <span>{t('comp.offlineBanner')}</span>
          {instances[0] && (
            <button type="button" onClick={onSwitchActiveOffline}>
              {t('comp.switchActive')}
            </button>
          )}
        </div>
      )}

      {/* Extension-declared tabs */}
      {manifest && manifest.tabs.length > 0 && !hasSelectedEntry && (
        <div
          class="row"
          role="tablist"
          aria-label={t('comp.tabsLabel')}
          style={{ gap: '6px', flexWrap: 'wrap' }}
        >
          {manifest.tabs.map((tab) => (
            <button
              key={tab.id}
              type="button"
              role="tab"
              aria-selected={activeTabId === tab.id ? 'true' : 'false'}
              class={activeTabId === tab.id ? 'primary' : ''}
              onClick={() => onSwitchTab(tab)}
              onKeyDown={(e) =>
                handleTabListKeyDown(
                  e,
                  manifest.tabs.map((tb) => tb.id),
                  activeTabId,
                  (nextId) => {
                    const nextTab = manifest.tabs.find((tb) => tb.id === nextId);
                    if (nextTab) onSwitchTab(nextTab);
                  },
                )
              }
            >
              {tab.label}
            </button>
          ))}
        </div>
      )}
    </>
  );
}

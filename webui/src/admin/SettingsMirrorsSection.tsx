import { useState } from 'preact/hooks';
import { type MessageKey, useI18n } from '../i18n';
import { IconShield } from '../shared/Icons';
import { adminPost } from './api';
import type { AppSettings, EnvInfo } from './SettingsPanel';

export interface SettingsCacheStats {
  entries: number;
  totalBytes: number;
  newestFetchedAt: number;
}

export interface SettingsResp {
  settings: AppSettings;
  proxyHasAuth?: boolean;
  settingsPath?: string;
  env: EnvInfo;
  capabilities?: { version?: string; versionLine?: string; optionCount?: number } | null;
  bridge?: unknown;
  systemProxyDetected?: string;
  idleExitCliDisabled?: boolean;
  cache?: SettingsCacheStats;
}

const CONFIG_SOURCE_KEYS: Record<string, MessageKey> = {
  online: 'settings.cfgSrcOnline',
  settings: 'settings.cfgSrcSettings',
  portable: 'settings.cfgSrcPortable',
  env: 'settings.cfgSrcEnv',
  standard: 'settings.cfgSrcStandard',
  flatpak: 'settings.cfgSrcFlatpak',
  fallback: 'settings.cfgSrcFallback',
};

export function resolveConfigSourceKey(src?: string): MessageKey | null {
  return src ? CONFIG_SOURCE_KEYS[src] || null : null;
}

export function resolveIdleSec(raw: string, fallback = 30): number {
  const trimmed = raw.trim();
  if (trimmed === '') return fallback;
  const n = Number.parseInt(trimmed, 10);
  if (!Number.isFinite(n)) return fallback;
  if (n < 10) return 10;
  if (n > 3600) return 3600;
  return n;
}

export function toSettingsDraft(settings: AppSettings, sec: number): AppSettings {
  return {
    mpvBin: settings.mpvBin || '',
    mpvConfigDir: settings.mpvConfigDir || '',
    proxyMode: settings.proxyMode || 'system',
    proxyUrl: settings.proxyUrl || '',
    githubMirror: settings.githubMirror || '',
    autoExitOnIdle: settings.autoExitOnIdle !== false,
    idleExitSec: sec,
  };
}

export interface SettingsMirrorsSectionProps {
  draft: AppSettings;
  isPro: boolean;
  busy: boolean;
  loadFailed: boolean;
  systemProxyDetected?: string;
  proxyHasAuth?: boolean;
  cache?: SettingsCacheStats;
  onDraftChange: (next: AppSettings) => void;
  onBusyChange: (busy: boolean) => void;
  onCacheUpdated: (cache: SettingsCacheStats) => void;
  onMsg: (msg: { kind: 'ok' | 'err' | 'info'; text: string } | null) => void;
}

export function SettingsMirrorsSection({
  draft,
  isPro,
  busy,
  loadFailed,
  systemProxyDetected,
  proxyHasAuth,
  cache,
  onDraftChange,
  onBusyChange,
  onCacheUpdated,
  onMsg,
}: SettingsMirrorsSectionProps) {
  const { t } = useI18n();
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<{ ok: boolean; text: string } | null>(null);

  const cacheKb = Math.round(((cache?.totalBytes || 0) / 1024) * 10) / 10;

  const testNetwork = async () => {
    setTesting(true);
    setTestResult(null);
    try {
      const res = await adminPost<{ ok: boolean; latencyMs: number; proxyUsed: string; error?: string }>(
        '/api/admin/settings/test-network',
        {
          proxyMode: draft.proxyMode,
          proxyUrl: draft.proxyUrl || '',
          githubMirror: draft.githubMirror || '',
        },
      );
      if (res.ok) {
        setTestResult({
          ok: true,
          text: t('settings.testNetOk', { ms: res.latencyMs, proxy: res.proxyUsed }),
        });
      } else {
        setTestResult({
          ok: false,
          text: t('settings.testNetFail', {
            proxy: res.proxyUsed || draft.proxyMode,
            err: res.error || 'error',
          }),
        });
      }
    } catch (e) {
      setTestResult({ ok: false, text: (e as Error).message });
    } finally {
      setTesting(false);
    }
  };

  const clearCache = async () => {
    onBusyChange(true);
    onMsg(null);
    try {
      const res = await adminPost<{ cache: SettingsCacheStats }>('/api/admin/settings/clear-cache', {});
      onCacheUpdated(res.cache);
      onMsg({ kind: 'ok', text: t('settings.cacheCleared') });
    } catch (e) {
      onMsg({ kind: 'err', text: (e as Error).message });
    } finally {
      onBusyChange(false);
    }
  };

  return (
    <div class="card stack">
      <strong>{t('settings.netTitle')}</strong>

      <div class="stack" style={{ gap: '8px' }}>
        <span class="small muted">{t('settings.proxyModeLabel')}</span>
        <fieldset
          class="seg-group"
          aria-label={t('settings.proxyModeLabel')}
          style={{ width: 'fit-content' }}
        >
          {(
            [
              ['system', t('settings.proxySystem')],
              ['custom', t('settings.proxyCustom')],
              ['direct', t('settings.proxyDirect')],
            ] as const
          ).map(([mode, label]) => (
            <button
              key={mode}
              type="button"
              aria-pressed={draft.proxyMode === mode ? 'true' : 'false'}
              class={`seg-btn ${draft.proxyMode === mode ? 'active' : ''}`}
              onClick={() => onDraftChange({ ...draft, proxyMode: mode })}
            >
              {label}
            </button>
          ))}
        </fieldset>
        {draft.proxyMode === 'system' && (
          <div class="small muted">
            {systemProxyDetected
              ? t('settings.systemProxyDetected', { val: systemProxyDetected })
              : t('settings.systemProxyNone')}
          </div>
        )}
        {draft.proxyMode === 'custom' && (
          <div class="stack" style={{ gap: '4px' }}>
            <div class="row between">
              <label class="small muted" htmlFor="settings-proxy-url">
                {t('settings.proxyUrlLabel')}
              </label>
              {proxyHasAuth && <span class="badge ok">{t('settings.proxyAuthStored')}</span>}
            </div>
            <input
              id="settings-proxy-url"
              type="text"
              placeholder={t('settings.proxyUrlPlaceholder')}
              value={draft.proxyUrl || ''}
              onInput={(e) => onDraftChange({ ...draft, proxyUrl: (e.target as HTMLInputElement).value })}
            />
          </div>
        )}
      </div>

      <div class="stack" style={{ gap: '6px' }}>
        <label class="small muted" htmlFor="settings-github-mirror">
          {t('settings.mirrorLabel')}
        </label>
        <div class="row" style={{ flexWrap: 'nowrap' }}>
          <input
            id="settings-github-mirror"
            type="text"
            placeholder={t('settings.mirrorPlaceholder')}
            value={draft.githubMirror || ''}
            onInput={(e) => onDraftChange({ ...draft, githubMirror: (e.target as HTMLInputElement).value })}
          />
          {draft.githubMirror && (
            <button
              type="button"
              class="ghost small"
              style={{ whiteSpace: 'nowrap' }}
              onClick={() => onDraftChange({ ...draft, githubMirror: '' })}
            >
              {t('settings.mirrorDirect')}
            </button>
          )}
        </div>
        <div class="row small muted" style={{ gap: '6px' }}>
          <IconShield size={14} />
          <span>{isPro ? t('settings.mirrorTrustNote') : t('settings.simpleMirrorTrustNote')}</span>
        </div>
      </div>

      <div class="row between" style={{ paddingTop: '8px', borderTop: '1px solid var(--border)' }}>
        <div class="row">
          <button type="button" disabled={testing} onClick={() => void testNetwork()}>
            {testing ? t('common.working') : t('settings.testNetBtn')}
          </button>
          {testResult && (
            <span
              class={testResult.ok ? 'badge ok' : 'badge err'}
              role={testResult.ok ? 'status' : 'alert'}
              aria-live={testResult.ok ? 'polite' : undefined}
            >
              {testResult.text}
            </span>
          )}
        </div>
        <div class="row">
          <span class="small muted">
            {t('settings.cacheSummary', { entries: cache?.entries || 0, kb: cacheKb })}
          </span>
          <button type="button" class="small" disabled={busy || loadFailed} onClick={() => void clearCache()}>
            {t('settings.clearCacheBtn')}
          </button>
        </div>
      </div>
    </div>
  );
}

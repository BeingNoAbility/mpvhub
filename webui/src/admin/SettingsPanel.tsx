import { useEffect, useState } from 'preact/hooks';
import { adminGet, adminPost } from './api';
import { useI18n } from '../i18n';
import { useUiMode } from './uiMode';
import { IconCheck, IconPower, IconShield } from '../shared/Icons';
import { ToggleSwitch } from '../shared/Controls';
import { ThemeSwitcher } from '../shared/theme';

export interface InstallHint {
  platform: string;
  hasWinget?: boolean;
  hasScoop?: boolean;
  hasBrew?: boolean;
  linuxPkgMgr?: string;
  command?: string;
  downloadUrl?: string;
}

export interface EnvInfo {
  os: string;
  arch: string;
  mpvBin: string;
  mpvFound: boolean;
  mpvKind?: string;
  configDir: string;
  configSource: string;
  isPortable: boolean;
  pickerSupported: boolean;
  installHint?: InstallHint;
}

export interface AppSettings {
  schemaVersion?: number;
  mpvBin?: string;
  mpvConfigDir?: string;
  proxyMode: 'system' | 'custom' | 'direct';
  proxyUrl?: string;
  githubMirror?: string;
  autoExitOnIdle?: boolean;
  idleExitSec: number;
}

interface SettingsResp {
  settings: AppSettings;
  proxyHasAuth?: boolean;
  settingsPath?: string;
  env: EnvInfo;
  capabilities?: { version?: string; optionCount?: number } | null;
  bridge?: unknown;
  systemProxyDetected?: string;
  idleExitCliDisabled?: boolean;
  cache?: { entries: number; totalBytes: number; newestFetchedAt: number };
}

function resolveIdleSec(raw: string, fallback = 30): number {
  const trimmed = raw.trim();
  if (trimmed === '') return fallback;
  const n = Number.parseInt(trimmed, 10);
  if (!Number.isFinite(n)) return fallback;
  if (n < 10) return 10;
  if (n > 3600) return 3600;
  return n;
}

export default function SettingsPanel({
  onQuitStudio,
  onSettingsSaved,
}: {
  onQuitStudio: () => void;
  onSettingsSaved?: (env: EnvInfo, version?: string, bridge?: unknown, optionCount?: number) => void;
}) {
  const { t } = useI18n();
  const { isPro } = useUiMode();
  const [data, setData] = useState<SettingsResp | null>(null);
  const [loadErr, setLoadErr] = useState('');
  const [draft, setDraft] = useState<AppSettings>({
    proxyMode: 'system',
    autoExitOnIdle: true,
    idleExitSec: 30,
  });
  const [idleSecInput, setIdleSecInput] = useState('30');
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [testing, setTesting] = useState(false);
  const [installingMpv, setInstallingMpv] = useState(false);
  const [msg, setMsg] = useState<{ kind: 'ok' | 'err' | 'info'; text: string } | null>(null);
  const [testResult, setTestResult] = useState<{ ok: boolean; text: string } | null>(null);
  const [cmdCopied, setCmdCopied] = useState(false);

  const load = async () => {
    setLoading(true);
    setLoadErr('');
    setMsg(null);
    try {
      const resp = await adminGet<SettingsResp>('/api/admin/settings');
      const sec = resp.settings.idleExitSec || 30;
      setData(resp);
      setIdleSecInput(String(sec));
      setDraft({
        mpvBin: resp.settings.mpvBin || '',
        mpvConfigDir: resp.settings.mpvConfigDir || '',
        proxyMode: resp.settings.proxyMode || 'system',
        proxyUrl: resp.settings.proxyUrl || '',
        githubMirror: resp.settings.githubMirror || '',
        autoExitOnIdle: resp.settings.autoExitOnIdle !== false,
        idleExitSec: sec,
      });
    } catch (e) {
      setData(null);
      setLoadErr((e as Error).message || '');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const save = async (override?: AppSettings) => {
    if (!data) return;
    const fallbackSec = data.settings.idleExitSec || 30;
    const resolvedSec = override ? override.idleExitSec : resolveIdleSec(idleSecInput, fallbackSec);
    const target: AppSettings = override || { ...draft, idleExitSec: resolvedSec };
    setIdleSecInput(String(resolvedSec));
    setBusy(true);
    setMsg(null);
    try {
      const resp = await adminPost<SettingsResp>('/api/admin/settings', target);
      const sec = resp.settings.idleExitSec || 30;
      setData(resp);
      setIdleSecInput(String(sec));
      setDraft({
        mpvBin: resp.settings.mpvBin || '',
        mpvConfigDir: resp.settings.mpvConfigDir || '',
        proxyMode: resp.settings.proxyMode || 'system',
        proxyUrl: resp.settings.proxyUrl || '',
        githubMirror: resp.settings.githubMirror || '',
        autoExitOnIdle: resp.settings.autoExitOnIdle !== false,
        idleExitSec: sec,
      });
      setMsg({ kind: 'ok', text: t('settings.savedOk', { path: resp.settingsPath || 'settings.json' }) });
      onSettingsSaved?.(resp.env, resp.capabilities?.version, resp.bridge, resp.capabilities?.optionCount);
    } catch (e) {
      setMsg({ kind: 'err', text: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

  const pickPath = async (kind: 'mpv-bin' | 'config-dir') => {
    setBusy(true);
    setMsg({ kind: 'info', text: t('settings.pickerOpenHint') });
    try {
      const res = await adminPost<{ path?: string; cancelled?: boolean; suggestedConfigDir?: string }>(
        '/api/admin/settings/pick-path',
        { kind },
      );
      if (res.cancelled || !res.path) {
        setMsg(null);
        return;
      }
      if (kind === 'mpv-bin') {
        const next: AppSettings = { ...draft, mpvBin: res.path };
        if (res.suggestedConfigDir && !draft.mpvConfigDir) {
          next.mpvConfigDir = res.suggestedConfigDir;
          setMsg({ kind: 'info', text: t('settings.portableSuggested') });
        } else {
          setMsg(null);
        }
        setDraft(next);
      } else {
        setDraft((prev) => ({ ...prev, mpvConfigDir: res.path }));
        setMsg(null);
      }
    } catch (e) {
      setMsg({ kind: 'err', text: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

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
        setTestResult({ ok: true, text: t('settings.testNetOk', { ms: res.latencyMs, proxy: res.proxyUsed }) });
      } else {
        setTestResult({ ok: false, text: t('settings.testNetFail', { proxy: res.proxyUsed || draft.proxyMode, err: res.error || 'error' }) });
      }
    } catch (e) {
      setTestResult({ ok: false, text: (e as Error).message });
    } finally {
      setTesting(false);
    }
  };

  const clearCache = async () => {
    setBusy(true);
    setMsg(null);
    try {
      const res = await adminPost<{ cache: { entries: number; totalBytes: number; newestFetchedAt: number } }>(
        '/api/admin/settings/clear-cache',
        {},
      );
      setData((prev) => (prev ? { ...prev, cache: res.cache } : prev));
      setMsg({ kind: 'ok', text: t('settings.cacheCleared') });
    } catch (e) {
      setMsg({ kind: 'err', text: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

  const installMpvWinget = async () => {
    setInstallingMpv(true);
    setMsg(null);
    try {
      const res = await adminPost<{ ok: boolean; env: EnvInfo; capabilities?: { version?: string; optionCount?: number }; bridge?: unknown }>(
        '/api/admin/env/install-mpv',
        {},
      );
      setData((prev) => (prev ? { ...prev, env: res.env, capabilities: res.capabilities, bridge: res.bridge } : prev));
      onSettingsSaved?.(res.env, res.capabilities?.version, res.bridge, res.capabilities?.optionCount);
      setMsg({
        kind: 'ok',
        text: t('wizard.s0.detectedOk', { ver: res.capabilities?.version || 'mpv', path: res.env.mpvBin }),
      });
    } catch (e) {
      setMsg({ kind: 'err', text: (e as Error).message });
    } finally {
      setInstallingMpv(false);
    }
  };

  const copyCommand = (cmd: string) => {
    if (!cmd) return;
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(cmd).then(() => {
        setCmdCopied(true);
        window.setTimeout(() => setCmdCopied(false), 1600);
      });
    }
  };

  if (loading) return <div class="card muted">{t('admin.loadingSettings')}</div>;

  const loadFailed = data === null;
  const env = data?.env;
  const cacheKb = Math.round(((data?.cache?.totalBytes || 0) / 1024) * 10) / 10;

  const formatConfigSource = (src?: string): string => {
    switch (src) {
      case 'online':
        return t('settings.cfgSrcOnline');
      case 'settings':
        return t('settings.cfgSrcSettings');
      case 'portable':
        return t('settings.cfgSrcPortable');
      case 'env':
        return t('settings.cfgSrcEnv');
      case 'standard':
        return t('settings.cfgSrcStandard');
      case 'flatpak':
        return t('settings.cfgSrcFlatpak');
      case 'fallback':
        return t('settings.cfgSrcFallback');
      default:
        return src || '';
    }
  };

  return (
    <div class="stack">
      <div class="card row between">
        <div>
          <h2 style={{ margin: '0 0 4px' }}>{isPro ? t('settings.title') : t('settings.simpleTitle')}</h2>
          <div class="small muted">{isPro ? t('settings.subtitle') : t('settings.simpleSubtitle')}</div>
        </div>
        <button type="button" class="primary" disabled={busy || loadFailed} onClick={() => void save()}>
          {busy ? t('common.saving') : t('settings.saveBtn')}
        </button>
      </div>

      {loadFailed && (
        <div class="banner err row between" role="alert" style={{ flexWrap: 'wrap', gap: '8px' }}>
          <span>{t('settings.loadFailedBanner', { msg: loadErr || t('settings.loadErrFallback') })}</span>
          <button type="button" onClick={() => void load()}>{t('common.retry')}</button>
        </div>
      )}

      {msg && (
        <div
          class={`banner ${msg.kind}`}
          role={msg.kind === 'err' ? 'alert' : 'status'}
          aria-live={msg.kind === 'err' ? undefined : 'polite'}
        >
          {msg.text}
        </div>
      )}

      {/* Card 0: Appearance Theme */}
      <div class="card row between" style={{ gap: '14px' }}>
        <div class="stack" style={{ gap: '2px' }}>
          <strong>{t('settings.appearanceTitle')}</strong>
          <span class="small muted">{t('settings.appearanceDesc')}</span>
        </div>
        <div style={{ minWidth: '220px' }}>
          <ThemeSwitcher />
        </div>
      </div>

      {/* Card 1: mpv Paths */}
      <div class="card stack">
        <div class="row between">
          <strong>{t('settings.envTitle')}</strong>
          {env?.mpvFound ? (
            <span class="badge ok">
              <IconCheck size={12} />
              {t('settings.mpvFound', { ver: data?.capabilities?.version || env.mpvKind || 'OK' })}
            </span>
          ) : (
            <span class="badge warn">{t('settings.mpvMissing')}</span>
          )}
        </div>

        <div class="stack" style={{ gap: '6px' }}>
          <label class="small muted" htmlFor="settings-mpv-bin">{t('settings.mpvBinLabel')}</label>
          <div class="row" style={{ flexWrap: 'nowrap' }}>
            <input
              id="settings-mpv-bin"
              type="text"
              placeholder={t('settings.mpvBinPlaceholder')}
              value={draft.mpvBin || ''}
              onInput={(e) => setDraft({ ...draft, mpvBin: (e.target as HTMLInputElement).value })}
            />
            {env?.pickerSupported && (
              <button type="button" disabled={busy} onClick={() => void pickPath('mpv-bin')} style={{ whiteSpace: 'nowrap' }}>
                {t('settings.browseBtn')}
              </button>
            )}
          </div>
          {env?.mpvFound && env.mpvBin && (
            <div class="small muted">
              {t('settings.activePath', { path: env.mpvBin })}{env.mpvKind === 'flatpak' ? ' (Flatpak)' : ''}
            </div>
          )}
        </div>

        <div class="stack" style={{ gap: '6px' }}>
          <label class="small muted" htmlFor="settings-config-dir">{t('settings.configDirLabel')}</label>
          <div class="row" style={{ flexWrap: 'nowrap' }}>
            <input
              id="settings-config-dir"
              type="text"
              placeholder={t('settings.configDirPlaceholder')}
              value={draft.mpvConfigDir || ''}
              onInput={(e) => setDraft({ ...draft, mpvConfigDir: (e.target as HTMLInputElement).value })}
            />
            {env?.pickerSupported && (
              <button type="button" disabled={busy} onClick={() => void pickPath('config-dir')} style={{ whiteSpace: 'nowrap' }}>
                {t('settings.browseBtn')}
              </button>
            )}
          </div>
          {env?.configDir && (
            <div class="row small muted" style={{ gap: '6px' }}>
              <span>{t('settings.activePath', { path: env.configDir })}</span>
              {isPro && env.configSource && (
                <span class="badge">{formatConfigSource(env.configSource)}</span>
              )}
            </div>
          )}
        </div>

        <div class="row between">
          <button
            type="button"
            class="ghost small"
            disabled={busy || loadFailed}
            onClick={() => void save({ ...draft, mpvBin: '', mpvConfigDir: '' })}
          >
            {t('settings.autoResetBtn')}
          </button>
          {!env?.mpvFound && env?.installHint && (
            <div class="row">
              {env.installHint.hasWinget && (
                <button type="button" class="primary small" disabled={installingMpv} onClick={() => void installMpvWinget()}>
                  {installingMpv ? t('wizard.s0.installing') : t('wizard.s0.wingetBtn')}
                </button>
              )}
              {env.installHint.command && (
                <button type="button" class="small" onClick={() => copyCommand(env.installHint!.command!)}>
                  <code>{env.installHint.command}</code> · {cmdCopied ? t('common.copied') : t('common.copy')}
                </button>
              )}
              {env.installHint.downloadUrl && (
                <a href={env.installHint.downloadUrl} target="_blank" rel="noopener noreferrer" class="small" style={{ color: 'var(--accent-soft)' }}>
                  {t('wizard.s0.downloadLink')}
                </a>
              )}
            </div>
          )}
        </div>
      </div>

      {/* Card 2: Network, Proxy & GitHub Mirror */}
      <div class="card stack">
        <strong>{t('settings.netTitle')}</strong>

        <div class="stack" style={{ gap: '8px' }}>
          <span class="small muted">{t('settings.proxyModeLabel')}</span>
          <div class="seg-group" role="group" aria-label={t('settings.proxyModeLabel')} style={{ width: 'fit-content' }}>
            {([
              ['system', t('settings.proxySystem')],
              ['custom', t('settings.proxyCustom')],
              ['direct', t('settings.proxyDirect')],
            ] as const).map(([mode, label]) => (
              <button
                key={mode}
                type="button"
                aria-pressed={draft.proxyMode === mode ? 'true' : 'false'}
                class={`seg-btn ${draft.proxyMode === mode ? 'active' : ''}`}
                onClick={() => setDraft({ ...draft, proxyMode: mode })}
              >
                {label}
              </button>
            ))}
          </div>
          {draft.proxyMode === 'system' && (
            <div class="small muted">
              {data?.systemProxyDetected
                ? t('settings.systemProxyDetected', { val: data.systemProxyDetected })
                : t('settings.systemProxyNone')}
            </div>
          )}
          {draft.proxyMode === 'custom' && (
            <div class="stack" style={{ gap: '4px' }}>
              <div class="row between">
                <label class="small muted" htmlFor="settings-proxy-url">{t('settings.proxyUrlLabel')}</label>
                {data?.proxyHasAuth && <span class="badge ok">{t('settings.proxyAuthStored')}</span>}
              </div>
              <input
                id="settings-proxy-url"
                type="text"
                placeholder={t('settings.proxyUrlPlaceholder')}
                value={draft.proxyUrl || ''}
                onInput={(e) => setDraft({ ...draft, proxyUrl: (e.target as HTMLInputElement).value })}
              />
            </div>
          )}
        </div>

        <div class="stack" style={{ gap: '6px' }}>
          <label class="small muted" htmlFor="settings-github-mirror">{t('settings.mirrorLabel')}</label>
          <div class="row" style={{ flexWrap: 'nowrap' }}>
            <input
              id="settings-github-mirror"
              type="text"
              placeholder={t('settings.mirrorPlaceholder')}
              value={draft.githubMirror || ''}
              onInput={(e) => setDraft({ ...draft, githubMirror: (e.target as HTMLInputElement).value })}
            />
            {draft.githubMirror && (
              <button type="button" class="ghost small" style={{ whiteSpace: 'nowrap' }} onClick={() => setDraft({ ...draft, githubMirror: '' })}>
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
              {t('settings.cacheSummary', { entries: data?.cache?.entries || 0, kb: cacheKb })}
            </span>
            <button type="button" class="small" disabled={busy || loadFailed} onClick={() => void clearCache()}>
              {t('settings.clearCacheBtn')}
            </button>
          </div>
        </div>
      </div>

      {/* Card 3: Lifecycle & Quit */}
      <div class="card stack">
        <div class="row between">
          <strong>{t('settings.lifeTitle')}</strong>
          {data?.idleExitCliDisabled && (
            <span class="badge warn">{t('settings.idleCliOverrideBadge')}</span>
          )}
        </div>
        <div class="row between">
          <span class="small">{t('settings.autoExitLabel')}</span>
          <ToggleSwitch
            checked={draft.autoExitOnIdle !== false}
            ariaLabel={t('settings.autoExitLabel')}
            onChange={(next) => setDraft({ ...draft, autoExitOnIdle: next })}
          />
        </div>
        {data?.idleExitCliDisabled && (
          <div class="banner small" role="status" aria-live="polite">
            {t('settings.idleCliOverrideHint')}
          </div>
        )}
        {draft.autoExitOnIdle !== false && isPro && (
          <div class="row" style={{ maxWidth: '300px' }}>
            <label class="small muted" htmlFor="settings-idle-sec">{t('settings.idleSecLabel')}</label>
            <input
              id="settings-idle-sec"
              type="number"
              min={10}
              max={3600}
              value={idleSecInput}
              onInput={(e) => {
                const raw = (e.target as HTMLInputElement).value;
                setIdleSecInput(raw);
                const parsed = Number.parseInt(raw.trim(), 10);
                if (Number.isFinite(parsed)) {
                  setDraft((prev) => ({ ...prev, idleExitSec: parsed }));
                }
              }}
              onBlur={() => {
                const clamped = resolveIdleSec(idleSecInput, data?.settings.idleExitSec || 30);
                setIdleSecInput(String(clamped));
                setDraft((prev) => ({ ...prev, idleExitSec: clamped }));
              }}
              style={{ width: '110px' }}
            />
          </div>
        )}
        <div class="row between" style={{ paddingTop: '8px', borderTop: '1px solid var(--border)' }}>
          <button type="button" class="primary" disabled={busy || loadFailed} onClick={() => void save()}>
            {busy ? t('common.saving') : t('settings.saveBtn')}
          </button>
          <button type="button" class="danger" onClick={onQuitStudio}>
            <IconPower size={14} />
            <span>{isPro ? t('settings.quitNowBtn') : t('settings.simpleQuitNowBtn')}</span>
          </button>
        </div>
      </div>
    </div>
  );
}

import { useCallback, useEffect, useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import { ToggleSwitch } from '../shared/Controls';
import { IconCheck, IconPower } from '../shared/Icons';
import { ThemeSwitcher } from '../shared/theme';
import { adminGet, adminPost } from './api';
import { resolveDetectedMpvVersion } from './mpvconf/mpvConfHelpers';
import {
  resolveConfigSourceKey,
  resolveIdleSec,
  SettingsMirrorsSection,
  type SettingsResp,
  toSettingsDraft,
} from './SettingsMirrorsSection';
import { useUiMode } from './uiMode';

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

function SettingsEnvCard({
  env,
  mpvVersion,
  draft,
  isPro,
  busy,
  loadFailed,
  installingMpv,
  cmdCopied,
  onDraftChange,
  onPickPath,
  onAutoReset,
  onInstallMpvWinget,
  onCopyCommand,
}: {
  env?: EnvInfo;
  mpvVersion?: string;
  draft: AppSettings;
  isPro: boolean;
  busy: boolean;
  loadFailed: boolean;
  installingMpv: boolean;
  cmdCopied: boolean;
  onDraftChange: (next: AppSettings) => void;
  onPickPath: (kind: 'mpv-bin' | 'config-dir') => void;
  onAutoReset: () => void;
  onInstallMpvWinget: () => void;
  onCopyCommand: (cmd: string) => void;
}) {
  const { t } = useI18n();
  const cfgSrcKey = resolveConfigSourceKey(env?.configSource);
  const cfgSrcText = cfgSrcKey ? t(cfgSrcKey) : env?.configSource || '';
  const installCmd = env?.installHint?.command;

  return (
    <div class="card stack">
      <div class="row between">
        <strong>{t('settings.envTitle')}</strong>
        {env?.mpvFound ? (
          <span class="badge ok">
            <IconCheck size={12} />
            {t('settings.mpvFound', { ver: mpvVersion || env.mpvKind || 'OK' })}
          </span>
        ) : (
          <span class="badge warn">{t('settings.mpvMissing')}</span>
        )}
      </div>

      <div class="stack" style={{ gap: '6px' }}>
        <label class="small muted" htmlFor="settings-mpv-bin">
          {t('settings.mpvBinLabel')}
        </label>
        <div class="row" style={{ flexWrap: 'nowrap' }}>
          <input
            id="settings-mpv-bin"
            type="text"
            placeholder={t('settings.mpvBinPlaceholder')}
            value={draft.mpvBin || ''}
            onInput={(e) => onDraftChange({ ...draft, mpvBin: (e.target as HTMLInputElement).value })}
          />
          {env?.pickerSupported && (
            <button
              type="button"
              disabled={busy}
              onClick={() => onPickPath('mpv-bin')}
              style={{ whiteSpace: 'nowrap' }}
            >
              {t('settings.browseBtn')}
            </button>
          )}
        </div>
        {env?.mpvFound && env.mpvBin && (
          <div class="small muted">
            {t('settings.activePath', { path: env.mpvBin })}
            {env.mpvKind === 'flatpak' ? ' (Flatpak)' : ''}
          </div>
        )}
      </div>

      <div class="stack" style={{ gap: '6px' }}>
        <label class="small muted" htmlFor="settings-config-dir">
          {t('settings.configDirLabel')}
        </label>
        <div class="row" style={{ flexWrap: 'nowrap' }}>
          <input
            id="settings-config-dir"
            type="text"
            placeholder={t('settings.configDirPlaceholder')}
            value={draft.mpvConfigDir || ''}
            onInput={(e) => onDraftChange({ ...draft, mpvConfigDir: (e.target as HTMLInputElement).value })}
          />
          {env?.pickerSupported && (
            <button
              type="button"
              disabled={busy}
              onClick={() => onPickPath('config-dir')}
              style={{ whiteSpace: 'nowrap' }}
            >
              {t('settings.browseBtn')}
            </button>
          )}
        </div>
        {env?.configDir && (
          <div class="row small muted" style={{ gap: '6px' }}>
            <span>{t('settings.activePath', { path: env.configDir })}</span>
            {isPro && env.configSource && <span class="badge">{cfgSrcText}</span>}
          </div>
        )}
      </div>

      <div class="row between">
        <button type="button" class="ghost small" disabled={busy || loadFailed} onClick={onAutoReset}>
          {t('settings.autoResetBtn')}
        </button>
        {!env?.mpvFound && env?.installHint && (
          <div class="row">
            {env.installHint.hasWinget && (
              <button
                type="button"
                class="primary small"
                disabled={installingMpv}
                onClick={onInstallMpvWinget}
              >
                {installingMpv ? t('wizard.s0.installing') : t('wizard.s0.wingetBtn')}
              </button>
            )}
            {installCmd && (
              <button type="button" class="small" onClick={() => onCopyCommand(installCmd)}>
                <code>{installCmd}</code> · {cmdCopied ? t('common.copied') : t('common.copy')}
              </button>
            )}
            {env.installHint.downloadUrl && (
              <a
                href={env.installHint.downloadUrl}
                target="_blank"
                rel="noopener noreferrer"
                class="small"
                style={{ color: 'var(--accent-soft)' }}
              >
                {t('wizard.s0.downloadLink')}
              </a>
            )}
          </div>
        )}
      </div>
    </div>
  );
}

function SettingsLifecycleCard({
  data,
  draft,
  idleSecInput,
  isPro,
  busy,
  loadFailed,
  onDraftChange,
  onIdleSecInputChange,
  onSave,
  onQuitStudio,
}: {
  data: SettingsResp | null;
  draft: AppSettings;
  idleSecInput: string;
  isPro: boolean;
  busy: boolean;
  loadFailed: boolean;
  onDraftChange: (updater: AppSettings | ((prev: AppSettings) => AppSettings)) => void;
  onIdleSecInputChange: (v: string) => void;
  onSave: () => void;
  onQuitStudio: () => void;
}) {
  const { t } = useI18n();
  return (
    <div class="card stack">
      <div class="row between">
        <strong>{t('settings.lifeTitle')}</strong>
        {data?.idleExitCliDisabled && <span class="badge warn">{t('settings.idleCliOverrideBadge')}</span>}
      </div>
      <div class="row between">
        <span class="small">{t('settings.autoExitLabel')}</span>
        <ToggleSwitch
          checked={draft.autoExitOnIdle !== false}
          ariaLabel={t('settings.autoExitLabel')}
          onChange={(next) => onDraftChange({ ...draft, autoExitOnIdle: next })}
        />
      </div>
      {data?.idleExitCliDisabled && (
        <div class="banner small" role="status" aria-live="polite">
          {t('settings.idleCliOverrideHint')}
        </div>
      )}
      {draft.autoExitOnIdle !== false && isPro && (
        <div class="row" style={{ maxWidth: '300px' }}>
          <label class="small muted" htmlFor="settings-idle-sec">
            {t('settings.idleSecLabel')}
          </label>
          <input
            id="settings-idle-sec"
            type="number"
            min={10}
            max={3600}
            value={idleSecInput}
            onInput={(e) => {
              const raw = (e.target as HTMLInputElement).value;
              onIdleSecInputChange(raw);
              const parsed = Number.parseInt(raw.trim(), 10);
              if (Number.isFinite(parsed)) onDraftChange((prev) => ({ ...prev, idleExitSec: parsed }));
            }}
            onBlur={() => {
              const clamped = resolveIdleSec(idleSecInput, data?.settings.idleExitSec || 30);
              onIdleSecInputChange(String(clamped));
              onDraftChange((prev) => ({ ...prev, idleExitSec: clamped }));
            }}
            style={{ width: '110px' }}
          />
        </div>
      )}
      <div class="row between" style={{ paddingTop: '8px', borderTop: '1px solid var(--border)' }}>
        <button type="button" class="primary" disabled={busy || loadFailed} onClick={onSave}>
          {busy ? t('common.saving') : t('settings.saveBtn')}
        </button>
        <button type="button" class="danger" onClick={onQuitStudio}>
          <IconPower size={14} />
          <span>{isPro ? t('settings.quitNowBtn') : t('settings.simpleQuitNowBtn')}</span>
        </button>
      </div>
    </div>
  );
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
  const [installingMpv, setInstallingMpv] = useState(false);
  const [msg, setMsg] = useState<{ kind: 'ok' | 'err' | 'info'; text: string } | null>(null);
  const [cmdCopied, setCmdCopied] = useState(false);

  const hydrateResp = useCallback((resp: SettingsResp) => {
    const sec = resp.settings.idleExitSec || 30;
    setData(resp);
    setIdleSecInput(String(sec));
    setDraft(toSettingsDraft(resp.settings, sec));
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    setLoadErr('');
    setMsg(null);
    try {
      hydrateResp(await adminGet<SettingsResp>('/api/admin/settings'));
    } catch (e) {
      setData(null);
      setLoadErr((e as Error).message || '');
    } finally {
      setLoading(false);
    }
  }, [hydrateResp]);

  useEffect(() => {
    void load();
  }, [load]);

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
      hydrateResp(resp);
      setMsg({ kind: 'ok', text: t('settings.savedOk', { path: resp.settingsPath || 'settings.json' }) });
      const detectedVer = resolveDetectedMpvVersion(
        resp.capabilities?.version,
        resp.capabilities?.versionLine,
      );
      onSettingsSaved?.(resp.env, detectedVer || undefined, resp.bridge, resp.capabilities?.optionCount);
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
        } else setMsg(null);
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

  const installMpvWinget = async () => {
    setInstallingMpv(true);
    setMsg(null);
    try {
      const res = await adminPost<{
        ok: boolean;
        env: EnvInfo;
        capabilities?: { version?: string; versionLine?: string; optionCount?: number };
        bridge?: unknown;
      }>('/api/admin/env/install-mpv', {});
      const detectedVer = resolveDetectedMpvVersion(res.capabilities?.version, res.capabilities?.versionLine);
      setData((prev) =>
        prev ? { ...prev, env: res.env, capabilities: res.capabilities, bridge: res.bridge } : prev,
      );
      onSettingsSaved?.(res.env, detectedVer || undefined, res.bridge, res.capabilities?.optionCount);
      setMsg({
        kind: 'ok',
        text: t('wizard.s0.detectedOk', { ver: detectedVer || 'mpv', path: res.env.mpvBin }),
      });
    } catch (e) {
      setMsg({ kind: 'err', text: (e as Error).message });
    } finally {
      setInstallingMpv(false);
    }
  };

  const copyCommand = (cmd: string) => {
    if (!cmd || !navigator.clipboard?.writeText) return;
    void navigator.clipboard.writeText(cmd).then(() => {
      setCmdCopied(true);
      window.setTimeout(() => setCmdCopied(false), 1600);
    });
  };

  if (loading) return <div class="card muted">{t('admin.loadingSettings')}</div>;
  const loadFailed = data === null;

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
          <button type="button" onClick={() => void load()}>
            {t('common.retry')}
          </button>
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

      <div class="card row between" style={{ gap: '14px' }}>
        <div class="stack" style={{ gap: '2px' }}>
          <strong>{t('settings.appearanceTitle')}</strong>
          <span class="small muted">{t('settings.appearanceDesc')}</span>
        </div>
        <div style={{ minWidth: '220px' }}>
          <ThemeSwitcher />
        </div>
      </div>

      <SettingsEnvCard
        env={data?.env}
        mpvVersion={resolveDetectedMpvVersion(data?.capabilities?.version, data?.capabilities?.versionLine)}
        draft={draft}
        isPro={isPro}
        busy={busy}
        loadFailed={loadFailed}
        installingMpv={installingMpv}
        cmdCopied={cmdCopied}
        onDraftChange={setDraft}
        onPickPath={(k) => void pickPath(k)}
        onAutoReset={() => void save({ ...draft, mpvBin: '', mpvConfigDir: '' })}
        onInstallMpvWinget={() => void installMpvWinget()}
        onCopyCommand={copyCommand}
      />

      <SettingsMirrorsSection
        draft={draft}
        isPro={isPro}
        busy={busy}
        loadFailed={loadFailed}
        systemProxyDetected={data?.systemProxyDetected}
        proxyHasAuth={data?.proxyHasAuth}
        cache={data?.cache}
        onDraftChange={setDraft}
        onBusyChange={setBusy}
        onCacheUpdated={(cache) => setData((prev) => (prev ? { ...prev, cache } : prev))}
        onMsg={setMsg}
      />

      <SettingsLifecycleCard
        data={data}
        draft={draft}
        idleSecInput={idleSecInput}
        isPro={isPro}
        busy={busy}
        loadFailed={loadFailed}
        onDraftChange={setDraft}
        onIdleSecInputChange={setIdleSecInput}
        onSave={() => void save()}
        onQuitStudio={onQuitStudio}
      />
    </div>
  );
}

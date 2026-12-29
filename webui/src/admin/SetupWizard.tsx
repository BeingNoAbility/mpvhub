import { useEffect, useState } from 'preact/hooks';
import { type MessageKey, useI18n } from '../i18n';
import { IconCheck, IconSparkles } from '../shared/Icons';
import { adminGet, adminPost } from './api';
import type { AppSettings, EnvInfo } from './SettingsPanel';
import { setOnboardingDone, setUiMode } from './uiMode';

export type WizardScenarioId = 'everyday' | 'anime' | 'cinema' | 'laptop';

interface ScenarioDef {
  id: WizardScenarioId;
  titleKey: MessageKey;
  descKey: MessageKey;
  highlightsKey: MessageKey;
  options: Record<string, string>;
}

const SCENARIOS: readonly [ScenarioDef, ...ScenarioDef[]] = [
  {
    id: 'everyday',
    titleKey: 'wizard.scen.everyday.title',
    descKey: 'wizard.scen.everyday.desc',
    highlightsKey: 'wizard.scen.everyday.tags',
    options: {
      hwdec: 'auto-safe',
      profile: 'high-quality',
      'keep-open': 'yes',
      'save-position-on-quit': 'yes',
      'sub-auto': 'fuzzy',
    },
  },
  {
    id: 'anime',
    titleKey: 'wizard.scen.anime.title',
    descKey: 'wizard.scen.anime.desc',
    highlightsKey: 'wizard.scen.anime.tags',
    options: {
      hwdec: 'auto-safe',
      profile: 'high-quality',
      deband: 'yes',
      'sub-ass-override': 'yes',
      'keep-open': 'yes',
      'save-position-on-quit': 'yes',
      'sub-auto': 'fuzzy',
    },
  },
  {
    id: 'cinema',
    titleKey: 'wizard.scen.cinema.title',
    descKey: 'wizard.scen.cinema.desc',
    highlightsKey: 'wizard.scen.cinema.tags',
    options: {
      hwdec: 'auto-safe',
      profile: 'high-quality',
      'tone-mapping': 'spline',
      'hdr-compute-peak': 'yes',
      'demuxer-max-bytes': '512MiB',
      'keep-open': 'yes',
      'save-position-on-quit': 'yes',
    },
  },
  {
    id: 'laptop',
    titleKey: 'wizard.scen.laptop.title',
    descKey: 'wizard.scen.laptop.desc',
    highlightsKey: 'wizard.scen.laptop.tags',
    options: {
      hwdec: 'auto-safe',
      profile: 'fast',
      scale: 'bilinear',
      'demuxer-max-bytes': '64MiB',
      'keep-open': 'yes',
      'save-position-on-quit': 'yes',
    },
  },
];

function WizardStep0MpvSetup({
  env,
  mpvVersion,
  busy,
  cmdCopied,
  manualMpvPath,
  step0Msg,
  onInstallWinget,
  onPickExisting,
  onRedetect,
  onCopyCmd,
  onManualPathChange,
  onBindManual,
  onContinue,
}: {
  env?: EnvInfo | null;
  mpvVersion?: string;
  busy: boolean;
  cmdCopied: boolean;
  manualMpvPath: string;
  step0Msg: { kind: 'ok' | 'err' | 'info'; text: string } | null;
  onInstallWinget: () => void;
  onPickExisting: () => void;
  onRedetect: () => void;
  onCopyCmd: (cmd: string) => void;
  onManualPathChange: (v: string) => void;
  onBindManual: () => void;
  onContinue: () => void;
}) {
  const { t } = useI18n();
  const installCmd = env?.installHint?.command;
  return (
    <div class="stack">
      {env?.mpvFound ? (
        <div class="banner ok row" role="status" aria-live="polite">
          <IconCheck size={14} />
          <span>{t('wizard.s0.detectedOk', { ver: mpvVersion || 'mpv', path: env.mpvBin })}</span>
        </div>
      ) : (
        <div class="card inset stack" style={{ gap: '10px', padding: '14px' }}>
          <div class="row" style={{ flexWrap: 'wrap', gap: '8px' }}>
            {env?.installHint?.hasWinget && (
              <button type="button" class="primary" disabled={busy} onClick={onInstallWinget}>
                {busy ? t('wizard.s0.installing') : t('wizard.s0.wingetBtn')}
              </button>
            )}
            {env?.pickerSupported && (
              <button
                type="button"
                class={env.installHint?.hasWinget ? '' : 'primary'}
                disabled={busy}
                onClick={onPickExisting}
              >
                {t('wizard.s0.browseBtn')}
              </button>
            )}
            <button type="button" disabled={busy} onClick={onRedetect}>
              {t('wizard.s0.redetectBtn')}
            </button>
            {env?.installHint?.downloadUrl && (
              <a
                href={env.installHint.downloadUrl}
                target="_blank"
                rel="noopener noreferrer"
                class="small"
                style={{ color: 'var(--accent-soft)', marginLeft: 'auto' }}
              >
                {t('wizard.s0.downloadLink')}
              </a>
            )}
          </div>

          {installCmd && (
            <div class="stack" style={{ gap: '4px' }}>
              <span class="small muted">{t('wizard.s0.cmdLabel')}</span>
              <div
                class="row between"
                style={{
                  background: 'var(--bg)',
                  padding: '8px 10px',
                  borderRadius: '8px',
                  border: '1px solid var(--border)',
                }}
              >
                <code class="small">{installCmd}</code>
                <button type="button" class="ghost small" onClick={() => onCopyCmd(installCmd)}>
                  {cmdCopied ? t('common.copied') : t('common.copy')}
                </button>
              </div>
            </div>
          )}

          <div class="row" style={{ flexWrap: 'nowrap' }}>
            <input
              type="text"
              aria-label={t('wizard.s0.manualPlaceholder')}
              placeholder={t('wizard.s0.manualPlaceholder')}
              value={manualMpvPath}
              onInput={(e) => onManualPathChange((e.target as HTMLInputElement).value)}
            />
            <button
              type="button"
              disabled={busy || !manualMpvPath.trim()}
              style={{ whiteSpace: 'nowrap' }}
              onClick={onBindManual}
            >
              {t('wizard.s0.manualBindBtn')}
            </button>
          </div>
        </div>
      )}

      {step0Msg && (
        <div
          class={`banner ${step0Msg.kind} small`}
          role={step0Msg.kind === 'err' ? 'alert' : 'status'}
          aria-live={step0Msg.kind === 'err' ? undefined : 'polite'}
        >
          {step0Msg.text}
        </div>
      )}

      <div class="row between">
        <button type="button" class="ghost small" disabled={busy} onClick={onContinue}>
          {t('wizard.s0.skipMpv')}
        </button>
        {env?.mpvFound && (
          <button type="button" class="primary" onClick={onContinue}>
            {t('wizard.next')}
          </button>
        )}
      </div>
    </div>
  );
}

function WizardStep3Confirm({
  selected,
  hasConfigDir,
  bridgeInstalled,
  connectMpv,
  bindKey,
  busy,
  onConnectMpvChange,
  onBindKeyChange,
  onBack,
  onFinishLater,
  onFinish,
}: {
  selected: ScenarioDef;
  hasConfigDir: boolean;
  bridgeInstalled: boolean;
  connectMpv: boolean;
  bindKey: boolean;
  busy: boolean;
  onConnectMpvChange: (v: boolean) => void;
  onBindKeyChange: (v: boolean) => void;
  onBack: () => void;
  onFinishLater: () => void;
  onFinish: () => void;
}) {
  const { t } = useI18n();
  return (
    <div class="stack">
      <div class="card inset stack" style={{ gap: '8px', padding: '14px' }}>
        <div class="row between">
          <strong>{t(selected.titleKey)}</strong>
          <span class="badge ok">{t('wizard.safePreviewSimple')}</span>
        </div>
        <div class="small muted">
          {t('wizard.s3.simpleSummary', { count: Object.keys(selected.options).length })}
        </div>
        {hasConfigDir && !bridgeInstalled && (
          <div class="stack" style={{ gap: '6px', paddingTop: '6px', borderTop: '1px solid var(--border)' }}>
            <label class="row small" style={{ cursor: 'pointer' }}>
              <input
                type="checkbox"
                checked={connectMpv}
                onChange={(e) => onConnectMpvChange((e.target as HTMLInputElement).checked)}
              />
              <span>{t('wizard.s3.simpleConnectMpv')}</span>
            </label>
            {connectMpv && (
              <label class="row small muted" style={{ cursor: 'pointer', paddingLeft: '22px' }}>
                <input
                  type="checkbox"
                  checked={bindKey}
                  onChange={(e) => onBindKeyChange((e.target as HTMLInputElement).checked)}
                />
                <span>{t('overview.bridgeBindKey')}</span>
              </label>
            )}
          </div>
        )}
      </div>
      <div class="row between">
        <button type="button" class="ghost" disabled={busy} onClick={onBack}>
          {t('wizard.back')}
        </button>
        <div class="row">
          <button type="button" disabled={busy} onClick={onFinishLater}>
            {t('wizard.finishLater')}
          </button>
          <button type="button" class="primary" disabled={busy} onClick={onFinish}>
            {busy ? t('common.working') : t('wizard.s3.simpleApplyBtn')}
          </button>
        </div>
      </div>
    </div>
  );
}

export default function SetupWizard({
  env,
  mpvVersion,
  optionCount,
  hasConfigDir,
  bridgeInstalled,
  onEnvUpdated,
  onInstallBridge,
  onApplyPreset,
  onClose,
}: {
  env?: EnvInfo | null;
  mpvVersion?: string;
  optionCount?: number;
  hasConfigDir: boolean;
  bridgeInstalled: boolean;
  onEnvUpdated?: (nextEnv: EnvInfo, ver?: string, bridge?: unknown, optCount?: number) => void;
  onInstallBridge: (bindKey: boolean) => Promise<boolean>;
  onApplyPreset: (opts: Record<string, string>, reason: string) => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const [step, setStep] = useState<0 | 1 | 2 | 3>(() => (env && !env.mpvFound ? 0 : 1));
  const [scenarioId, setScenarioId] = useState<WizardScenarioId>('everyday');
  const [connectMpv, setConnectMpv] = useState(!bridgeInstalled && hasConfigDir);
  const [bindKey, setBindKey] = useState(true);
  const [busy, setBusy] = useState(false);
  const [step0Msg, setStep0Msg] = useState<{ kind: 'ok' | 'err' | 'info'; text: string } | null>(null);
  const [manualMpvPath, setManualMpvPath] = useState('');
  const [cmdCopied, setCmdCopied] = useState(false);

  useEffect(() => {
    if (hasConfigDir && !bridgeInstalled) setConnectMpv(true);
    else if (bridgeInstalled) setConnectMpv(false);
  }, [hasConfigDir, bridgeInstalled]);

  const selected = SCENARIOS.find((s) => s.id === scenarioId) || SCENARIOS[0];
  const skipStaySimple = () => {
    setOnboardingDone(true);
    onClose();
  };
  const skipToPro = () => {
    setUiMode('pro');
    setOnboardingDone(true);
    onClose();
  };

  const redetectMpv = async () => {
    setBusy(true);
    setStep0Msg(null);
    try {
      const res = await adminGet<{ env: EnvInfo; capabilities?: { version?: string; optionCount?: number } }>(
        '/api/admin/env',
      );
      onEnvUpdated?.(res.env, res.capabilities?.version, undefined, res.capabilities?.optionCount);
      if (res.env.mpvFound)
        setStep0Msg({
          kind: 'ok',
          text: t('wizard.s0.detectedOk', { ver: res.capabilities?.version || 'mpv', path: res.env.mpvBin }),
        });
    } catch (e) {
      setStep0Msg({ kind: 'err', text: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

  const installWithWinget = async () => {
    setBusy(true);
    setStep0Msg({ kind: 'info', text: t('wizard.s0.installing') });
    try {
      const res = await adminPost<{
        ok: boolean;
        env: EnvInfo;
        capabilities?: { version?: string; optionCount?: number };
        bridge?: unknown;
      }>('/api/admin/env/install-mpv', {});
      onEnvUpdated?.(res.env, res.capabilities?.version, res.bridge, res.capabilities?.optionCount);
      if (res.env.mpvFound)
        setStep0Msg({
          kind: 'ok',
          text: t('wizard.s0.detectedOk', { ver: res.capabilities?.version || 'mpv', path: res.env.mpvBin }),
        });
    } catch (e) {
      setStep0Msg({ kind: 'err', text: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

  const bindMpvPath = async (binPath: string, suggestedConfigDir?: string) => {
    const clean = binPath.trim();
    if (!clean) return;
    setBusy(true);
    setStep0Msg(null);
    try {
      const cur = await adminGet<{ settings: AppSettings }>('/api/admin/settings');
      const nextSettings: AppSettings = {
        ...cur.settings,
        mpvBin: clean,
        mpvConfigDir: suggestedConfigDir || cur.settings.mpvConfigDir || '',
      };
      const saved = await adminPost<{
        env: EnvInfo;
        capabilities?: { version?: string; optionCount?: number };
        bridge?: unknown;
      }>('/api/admin/settings', nextSettings);
      onEnvUpdated?.(saved.env, saved.capabilities?.version, saved.bridge, saved.capabilities?.optionCount);
      if (suggestedConfigDir)
        setStep0Msg({ kind: 'ok', text: t('wizard.s0.portableBound', { dir: suggestedConfigDir }) });
      else if (saved.env.mpvFound)
        setStep0Msg({
          kind: 'ok',
          text: t('wizard.s0.detectedOk', {
            ver: saved.capabilities?.version || 'mpv',
            path: saved.env.mpvBin,
          }),
        });
    } catch (e) {
      setStep0Msg({ kind: 'err', text: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

  const pickExistingMpv = async () => {
    setBusy(true);
    setStep0Msg({ kind: 'info', text: t('settings.pickerOpenHint') });
    try {
      const picked = await adminPost<{ path?: string; cancelled?: boolean; suggestedConfigDir?: string }>(
        '/api/admin/settings/pick-path',
        { kind: 'mpv-bin' },
      );
      if (picked.cancelled || !picked.path) {
        setStep0Msg(null);
        return;
      }
      await bindMpvPath(picked.path, picked.suggestedConfigDir);
    } catch (e) {
      setStep0Msg({ kind: 'err', text: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

  const copyCmd = (cmd: string) => {
    if (!cmd || !navigator.clipboard?.writeText) return;
    void navigator.clipboard.writeText(cmd).then(() => {
      setCmdCopied(true);
      window.setTimeout(() => setCmdCopied(false), 1600);
    });
  };

  const finishWizard = async () => {
    setBusy(true);
    try {
      if (connectMpv && hasConfigDir && !bridgeInstalled) {
        const ok = await onInstallBridge(bindKey);
        if (!ok) {
          setBusy(false);
          return;
        }
      }
      setOnboardingDone(true);
      onClose();
      onApplyPreset(selected.options, `wizard-${selected.id}`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div class="wizard-card stack">
      <div class="row between" style={{ alignItems: 'flex-start' }}>
        <div class="stack" style={{ gap: '3px' }}>
          <div class="row" style={{ gap: '8px' }}>
            <span class="badge accent">
              <IconSparkles size={12} />{' '}
              {step === 0 ? t('wizard.s0.badge') : t('wizard.stepBadge', { step, total: 3 })}
            </span>
            <strong>{step === 0 ? t('wizard.s0.title') : t('wizard.title')}</strong>
          </div>
          <div class="small muted">{step === 0 ? t('wizard.s0.desc') : t('wizard.subtitle')}</div>
        </div>
        <button type="button" class="ghost small" onClick={skipStaySimple}>
          {t('wizard.skipSimple')}
        </button>
      </div>

      {step === 0 && (
        <WizardStep0MpvSetup
          env={env}
          mpvVersion={mpvVersion}
          busy={busy}
          cmdCopied={cmdCopied}
          manualMpvPath={manualMpvPath}
          step0Msg={step0Msg}
          onInstallWinget={() => void installWithWinget()}
          onPickExisting={() => void pickExistingMpv()}
          onRedetect={() => void redetectMpv()}
          onCopyCmd={copyCmd}
          onManualPathChange={setManualMpvPath}
          onBindManual={() => void bindMpvPath(manualMpvPath)}
          onContinue={() => setStep(1)}
        />
      )}

      {step === 1 && (
        <div class="stack">
          <div
            style={{
              display: 'grid',
              gridTemplateColumns: 'repeat(auto-fit, minmax(240px, 1fr))',
              gap: '12px',
            }}
          >
            <button
              type="button"
              class="scenario-card selected"
              onClick={() => {
                setUiMode('simple');
                setStep(2);
              }}
            >
              <strong>{t('wizard.s1.simpleTitle')}</strong>
              <span class="small muted">{t('wizard.s1.simpleDesc')}</span>
            </button>
            <button type="button" class="scenario-card" onClick={skipToPro}>
              <strong>{t('wizard.s1.proTitle')}</strong>
              <span class="small muted">
                {optionCount && optionCount > 0
                  ? t('wizard.s1.proDescCount', { count: optionCount })
                  : t('wizard.s1.proDesc')}
              </span>
            </button>
          </div>
        </div>
      )}

      {step === 2 && (
        <div class="stack">
          <div class="small" style={{ fontWeight: 500 }}>
            {t('wizard.s2.question')}
          </div>
          <fieldset
            style={{
              display: 'grid',
              gridTemplateColumns: 'repeat(auto-fit, minmax(220px, 1fr))',
              gap: '10px',
            }}
            aria-label={t('wizard.s2.question')}
          >
            {SCENARIOS.map((sc) => (
              <button
                key={sc.id}
                type="button"
                aria-pressed={scenarioId === sc.id ? 'true' : 'false'}
                class={`scenario-card ${scenarioId === sc.id ? 'selected' : ''}`}
                onClick={() => setScenarioId(sc.id)}
              >
                <div class="row between" style={{ width: '100%' }}>
                  <strong>{t(sc.titleKey)}</strong>
                  {scenarioId === sc.id && <IconCheck size={14} />}
                </div>
                <span class="small muted">{t(sc.descKey)}</span>
                <span class="badge" style={{ marginTop: '4px' }}>
                  {t(sc.highlightsKey)}
                </span>
              </button>
            ))}
          </fieldset>
          <div class="row between">
            <button type="button" class="ghost" onClick={() => setStep(1)}>
              {t('wizard.back')}
            </button>
            <button type="button" class="primary" onClick={() => setStep(3)}>
              {t('wizard.next')}
            </button>
          </div>
        </div>
      )}

      {step === 3 && (
        <WizardStep3Confirm
          selected={selected}
          hasConfigDir={hasConfigDir}
          bridgeInstalled={bridgeInstalled}
          connectMpv={connectMpv}
          bindKey={bindKey}
          busy={busy}
          onConnectMpvChange={setConnectMpv}
          onBindKeyChange={setBindKey}
          onBack={() => setStep(2)}
          onFinishLater={skipStaySimple}
          onFinish={() => void finishWizard()}
        />
      )}
    </div>
  );
}

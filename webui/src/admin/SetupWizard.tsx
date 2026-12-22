import { useState } from 'preact/hooks';
import { useI18n, type MessageKey } from '../i18n';
import { IconCheck, IconSparkles } from '../shared/Icons';
import { setOnboardingDone, setUiMode } from './uiMode';

export type WizardScenarioId = 'everyday' | 'anime' | 'cinema' | 'laptop';

interface ScenarioDef {
  id: WizardScenarioId;
  titleKey: MessageKey;
  descKey: MessageKey;
  highlightsKey: MessageKey;
  options: Record<string, string>;
}

const SCENARIOS: ScenarioDef[] = [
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

export default function SetupWizard({
  hasConfigDir,
  bridgeInstalled,
  onInstallBridge,
  onApplyPreset,
  onClose,
}: {
  hasConfigDir: boolean;
  bridgeInstalled: boolean;
  onInstallBridge: (bindKey: boolean) => Promise<boolean>;
  onApplyPreset: (opts: Record<string, string>, reason: string) => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const [step, setStep] = useState<1 | 2 | 3>(1);
  const [scenarioId, setScenarioId] = useState<WizardScenarioId>('everyday');
  const [connectMpv, setConnectMpv] = useState(!bridgeInstalled && hasConfigDir);
  const [bindKey, setBindKey] = useState(true);
  const [busy, setBusy] = useState(false);

  const selected = SCENARIOS.find((s) => s.id === scenarioId) || SCENARIOS[0];

  const skipToPro = () => {
    setUiMode('pro');
    setOnboardingDone(true);
    onClose();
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
            <span class="badge accent"><IconSparkles size={12} /> {t('wizard.stepBadge', { step, total: 3 })}</span>
            <strong>{t('wizard.title')}</strong>
          </div>
          <div class="small muted">{t('wizard.subtitle')}</div>
        </div>
        <button type="button" class="ghost small" onClick={skipToPro}>
          {t('wizard.skipPro')}
        </button>
      </div>

      {step === 1 && (
        <div class="stack">
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(240px, 1fr))', gap: '12px' }}>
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
            <button
              type="button"
              class="scenario-card"
              onClick={skipToPro}
            >
              <strong>{t('wizard.s1.proTitle')}</strong>
              <span class="small muted">{t('wizard.s1.proDesc')}</span>
            </button>
          </div>
        </div>
      )}

      {step === 2 && (
        <div class="stack">
          <div class="small" style={{ fontWeight: 500 }}>{t('wizard.s2.question')}</div>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(220px, 1fr))', gap: '10px' }}>
            {SCENARIOS.map((sc) => (
              <button
                key={sc.id}
                type="button"
                class={`scenario-card ${scenarioId === sc.id ? 'selected' : ''}`}
                onClick={() => setScenarioId(sc.id)}
              >
                <div class="row between" style={{ width: '100%' }}>
                  <strong>{t(sc.titleKey)}</strong>
                  {scenarioId === sc.id && <IconCheck size={14} />}
                </div>
                <span class="small muted">{t(sc.descKey)}</span>
                <span class="badge" style={{ marginTop: '4px' }}>{t(sc.highlightsKey)}</span>
              </button>
            ))}
          </div>
          <div class="row between">
            <button type="button" class="ghost" onClick={() => setStep(1)}>{t('wizard.back')}</button>
            <button type="button" class="primary" onClick={() => setStep(3)}>{t('wizard.next')}</button>
          </div>
        </div>
      )}

      {step === 3 && (
        <div class="stack">
          <div class="card inset stack" style={{ gap: '8px', padding: '14px' }}>
            <div class="row between">
              <strong>{t(selected.titleKey)}</strong>
              <span class="badge ok">{t('wizard.safePreviewBadge')}</span>
            </div>
            <div class="small muted">{t('wizard.s3.summary', { count: Object.keys(selected.options).length })}</div>
            {hasConfigDir && !bridgeInstalled && (
              <div class="stack" style={{ gap: '6px', paddingTop: '6px', borderTop: '1px solid var(--border)' }}>
                <label class="row small" style={{ cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={connectMpv}
                    onChange={(e) => setConnectMpv((e.target as HTMLInputElement).checked)}
                  />
                  <span>{t('wizard.s3.connectMpv')}</span>
                </label>
                {connectMpv && (
                  <label class="row small muted" style={{ cursor: 'pointer', paddingLeft: '22px' }}>
                    <input
                      type="checkbox"
                      checked={bindKey}
                      onChange={(e) => setBindKey((e.target as HTMLInputElement).checked)}
                    />
                    <span>{t('overview.bridgeBindKey')}</span>
                  </label>
                )}
              </div>
            )}
          </div>
          <div class="row between">
            <button type="button" class="ghost" disabled={busy} onClick={() => setStep(2)}>{t('wizard.back')}</button>
            <div class="row">
              <button
                type="button"
                disabled={busy}
                onClick={() => {
                  setOnboardingDone(true);
                  onClose();
                }}
              >
                {t('wizard.finishLater')}
              </button>
              <button type="button" class="primary" disabled={busy} onClick={() => void finishWizard()}>
                {busy ? t('common.working') : t('wizard.s3.applyBtn')}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

import { useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import { CategoryIcon, IconSliders, IconSparkles, IllustCinemaHome } from '../shared/Icons';
import { type PublicInstance, pickExtDisplayName } from '../shared/types';
import type { AdminStatus, BridgeStatus, NavKey } from './AdminAuthGate';
import { adminPost } from './api';
import type { EnvInfo } from './SettingsPanel';
import SetupWizard from './SetupWizard';
import { useUiMode } from './uiMode';

export function ActiveWindowsBar({
  instances,
  activeInstance,
  onSelectInstance,
}: {
  instances: PublicInstance[];
  activeInstance: PublicInstance | null;
  onSelectInstance: (instanceId: string) => void;
}) {
  const { t } = useI18n();
  if (instances.length === 0) return null;

  return (
    <div class="card row between">
      <fieldset class="row" aria-label={t('admin.activeWindows')}>
        <span class="small muted">{t('admin.activeWindows')}</span>
        {instances.map((inst) => (
          <button
            key={inst.instanceId}
            type="button"
            aria-pressed={activeInstance?.instanceId === inst.instanceId ? 'true' : 'false'}
            class={activeInstance?.instanceId === inst.instanceId ? 'primary' : ''}
            onClick={() => onSelectInstance(inst.instanceId)}
          >
            {inst.displayName}
          </button>
        ))}
      </fieldset>
      <span class="badge ok">{t('admin.connectedWindows', { count: instances.length })}</span>
    </div>
  );
}

function BridgeSetupCard({
  installed,
  isPro,
  bridgeBindKey,
  bridgeBusy,
  bridgeErr,
  bridgeMsg,
  onBindKeyChange,
  onInstall,
}: {
  installed: boolean;
  isPro: boolean;
  bridgeBindKey: boolean;
  bridgeBusy: boolean;
  bridgeErr: string;
  bridgeMsg: string;
  onBindKeyChange: (v: boolean) => void;
  onInstall: () => void;
}) {
  const { t } = useI18n();
  return (
    <div class="wizard-card stack">
      <div class="row between">
        <strong>
          {installed
            ? t('overview.bridgeUpdateTitle')
            : isPro
              ? t('overview.bridgeTitle')
              : t('overview.simpleBridgeTitle')}
        </strong>
        {isPro && <code class="small muted">scripts/mpvhub.lua</code>}
      </div>
      <div class="small muted">{isPro ? t('overview.bridgeDesc') : t('overview.simpleBridgeDesc')}</div>
      <div class="row between" style={{ flexWrap: 'wrap', gap: '8px' }}>
        <label class="row small" style={{ cursor: 'pointer' }}>
          <input
            type="checkbox"
            checked={bridgeBindKey}
            onChange={(e) => onBindKeyChange((e.target as HTMLInputElement).checked)}
          />
          <span>{t('overview.bridgeBindKey')}</span>
        </label>
        <button type="button" class="primary" disabled={bridgeBusy} onClick={onInstall}>
          {installed
            ? t('overview.bridgeBtnUpdate')
            : isPro
              ? t('overview.bridgeBtnInstall')
              : t('overview.simpleBridgeBtnInstall')}
        </button>
      </div>
      {bridgeErr && (
        <div class="banner err small" role="alert">
          {bridgeErr}
        </div>
      )}
      {bridgeMsg && (
        <div class="banner ok small" role="status" aria-live="polite">
          {bridgeMsg}
        </div>
      )}
    </div>
  );
}

function EmptyOverviewTasks({
  isSimple,
  onNavigate,
}: {
  isSimple: boolean;
  onNavigate: (nav: NavKey) => void;
}) {
  const { t } = useI18n();
  return (
    <div class="stack" style={{ gap: '16px' }}>
      {isSimple ? (
        <div class="welcome-hero">
          <IllustCinemaHome />
          <div class="stack" style={{ gap: '8px', flex: 1 }}>
            <div style={{ fontWeight: 600, fontSize: '15px' }}>{t('overview.welcomeLead')}</div>
            <div class="stack small muted" style={{ gap: '5px' }}>
              <div class="row" style={{ gap: '8px' }}>
                <span class="step-dot">1</span>
                <span>{t('overview.step1')}</span>
              </div>
              <div class="row" style={{ gap: '8px' }}>
                <span class="step-dot">2</span>
                <span>{t('overview.step2')}</span>
              </div>
            </div>
          </div>
        </div>
      ) : (
        <p class="small muted" style={{ margin: 0 }}>
          {t('overview.noInstancesHint')}
        </p>
      )}
      <div
        style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(220px, 1fr))', gap: '12px' }}
      >
        <button type="button" class="task-card" onClick={() => onNavigate('store')}>
          <div class="row" style={{ flexWrap: 'nowrap' }}>
            <CategoryIcon category="ui" size={16} />
            <strong style={{ color: 'var(--text)' }}>{t('overview.taskStoreTitle')}</strong>
          </div>
          <span class="small muted">{t('overview.taskStoreDesc')}</span>
        </button>
        <button type="button" class="task-card" onClick={() => onNavigate('mpvconf')}>
          <div class="row" style={{ flexWrap: 'nowrap' }}>
            <span class="cat-icon cat-ui">
              <IconSliders size={16} />
            </span>
            <strong style={{ color: 'var(--text)' }}>{t('overview.taskConfigTitle')}</strong>
          </div>
          <span class="small muted">{t('overview.taskConfigDesc')}</span>
        </button>
        <button type="button" class="task-card" onClick={() => onNavigate('doctor')}>
          <div class="row" style={{ flexWrap: 'nowrap' }}>
            <CategoryIcon category="script" size={16} />
            <strong style={{ color: 'var(--text)' }}>{t('overview.taskDoctorTitle')}</strong>
          </div>
          <span class="small muted">{t('overview.taskDoctorDesc')}</span>
        </button>
        <button type="button" class="task-card" onClick={() => onNavigate('companion')}>
          <div class="row" style={{ flexWrap: 'nowrap' }}>
            <CategoryIcon category="extension" size={16} />
            <strong style={{ color: 'var(--text)' }}>{t('overview.taskPhoneTitle')}</strong>
          </div>
          <span class="small muted">{t('overview.taskPhoneDesc')}</span>
        </button>
      </div>
    </div>
  );
}

export interface HomeDashboardProps {
  status: AdminStatus | null;
  instances: PublicInstance[];
  manualWizardOpen: boolean;
  onSetManualWizardOpen: (open: boolean) => void;
  onEnvUpdated: (nextEnv: EnvInfo, ver?: string, nextBridge?: unknown, optCount?: number) => void;
  onBridgeUpdated: (bridge: BridgeStatus) => void;
  onApplyPreset: (opts: Record<string, string>, reason: string) => void;
  onNavigate: (nav: NavKey) => void;
  onTuneExtension: (instanceId: string, pluginId: string) => void;
}

export function HomeDashboard({
  status,
  instances,
  manualWizardOpen,
  onSetManualWizardOpen,
  onEnvUpdated,
  onBridgeUpdated,
  onApplyPreset,
  onNavigate,
  onTuneExtension,
}: HomeDashboardProps) {
  const { t, locale } = useI18n();
  const { isSimple, isPro, onboardingDone } = useUiMode();
  const [bridgeBindKey, setBridgeBindKey] = useState(true);
  const [bridgeBusy, setBridgeBusy] = useState(false);
  const [bridgeMsg, setBridgeMsg] = useState('');
  const [bridgeErr, setBridgeErr] = useState('');

  const installBridge = async (bindKeyOverride?: boolean): Promise<boolean> => {
    const useKey = bindKeyOverride !== undefined ? bindKeyOverride : bridgeBindKey;
    setBridgeBusy(true);
    setBridgeMsg('');
    setBridgeErr('');
    try {
      const res = await adminPost<{ ok: boolean; bridge: BridgeStatus }>('/api/admin/init', {
        bindKey: useKey ? 'Ctrl+,' : '',
      });
      onBridgeUpdated(res.bridge);
      setBridgeMsg(t('overview.bridgeDone', { path: res.bridge.scriptPath || 'scripts/mpvhub.lua' }));
      return true;
    } catch (e) {
      setBridgeErr((e as Error).message);
      return false;
    } finally {
      setBridgeBusy(false);
    }
  };

  const bridge = status?.bridge;
  const autoShowWizard = Boolean(status && !onboardingDone && !bridge?.installed && instances.length === 0);
  const showWizard = manualWizardOpen || autoShowWizard;
  const showBridgeCard = Boolean(
    !showWizard && status?.mpvConfigDir && bridge && (!bridge.installed || !bridge.upToDate),
  );
  const showMpvMissingCard = Boolean(!showWizard && status?.env && !status.env.mpvFound);
  const bridgeReady = Boolean(bridge?.installed && bridge.upToDate);

  return (
    <div class="stack">
      {showWizard && (
        <SetupWizard
          env={status?.env}
          mpvVersion={status?.capabilities?.version}
          optionCount={status?.capabilities?.optionCount}
          hasConfigDir={Boolean(status?.mpvConfigDir)}
          bridgeInstalled={Boolean(bridge?.installed)}
          onEnvUpdated={onEnvUpdated}
          onInstallBridge={(bk) => installBridge(bk)}
          onApplyPreset={onApplyPreset}
          onClose={() => onSetManualWizardOpen(false)}
        />
      )}

      {showMpvMissingCard && (
        <div
          class="banner row between"
          role="status"
          aria-live="polite"
          style={{ flexWrap: 'wrap', gap: '8px' }}
        >
          <div class="stack" style={{ gap: '2px' }}>
            <strong>{t('overview.mpvMissingTitle')}</strong>
            <span class="small">{t('overview.mpvMissingDesc')}</span>
          </div>
          <button type="button" class="primary small" onClick={() => onNavigate('settings')}>
            {t('overview.mpvMissingBtn')}
          </button>
        </div>
      )}

      {showBridgeCard && bridge && (
        <BridgeSetupCard
          installed={bridge.installed}
          isPro={isPro}
          bridgeBindKey={bridgeBindKey}
          bridgeBusy={bridgeBusy}
          bridgeErr={bridgeErr}
          bridgeMsg={bridgeMsg}
          onBindKeyChange={setBridgeBindKey}
          onInstall={() => void installBridge()}
        />
      )}

      <div class="card stack">
        <div class="row between">
          <h2 style={{ margin: 0 }}>{isPro ? t('overview.title') : t('overview.simpleTitle')}</h2>
          {!showWizard && (
            <button type="button" class="ghost small" onClick={() => onSetManualWizardOpen(true)}>
              <IconSparkles size={13} />
              <span>{t('wizard.reopenBtn')}</span>
            </button>
          )}
        </div>

        {(isPro || instances.length > 0 || bridgeReady) && (
          <div class="row" style={{ flexWrap: 'wrap' }}>
            {isPro && (
              <>
                <span class="badge">
                  {t('overview.configDir', { dir: status?.mpvConfigDir || t('overview.configDirOffline') })}
                </span>
                <span class="badge ok">{t('overview.localSafePlane')}</span>
                <span class="badge">{t('overview.activeCount', { count: instances.length })}</span>
              </>
            )}
            {!isPro && instances.length > 0 && (
              <span class="badge ok">{t('overview.playingCount', { count: instances.length })}</span>
            )}
            {bridgeReady && (
              <span class="badge ok">{isPro ? t('overview.bridgeInstalled') : t('overview.readyBadge')}</span>
            )}
          </div>
        )}

        {bridgeErr && !showBridgeCard && (
          <div class="banner err small" role="alert">
            {bridgeErr}
          </div>
        )}
        {bridgeMsg && bridgeReady && (
          <div class="banner ok small" role="status" aria-live="polite">
            {bridgeMsg}
          </div>
        )}

        {instances.length === 0 ? (
          <EmptyOverviewTasks isSimple={isSimple} onNavigate={onNavigate} />
        ) : (
          <div class="stack">
            {instances.map((inst) => (
              <div key={inst.instanceId} class="card inset row between">
                <div>
                  <strong>{inst.displayName}</strong>
                  {isPro && (
                    <div class="small muted">
                      {t('overview.instanceMeta', { pid: inst.mpvPid, id: inst.instanceId })}
                    </div>
                  )}
                </div>
                <div class="row">
                  {(inst.extensions || [])
                    .filter((e) => e.capabilities?.adminSchema)
                    .map((ext) => (
                      <button
                        key={ext.pluginId}
                        type="button"
                        class="primary"
                        onClick={() => onTuneExtension(inst.instanceId, ext.pluginId)}
                      >
                        {t('overview.tuneExt', { name: pickExtDisplayName(ext, locale) })}
                      </button>
                    ))}
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

import { useState } from 'preact/hooks';
import { pickLocalizedField, translate, useI18n } from '../../i18n';
import { CategoryIcon } from '../../shared/Icons';
import { type CASConflictPayload, type FileRevision, formatMpvKeyDisplay } from '../../shared/types';
import { adminGet, adminPost } from '../api';
import { useUiMode } from '../uiMode';
import * as S from './storeHelpers';

export interface OptConflictState {
  diskDiff: string;
  actualRevision: FileRevision;
  secretsRedacted?: boolean;
}

export async function postPluginKeybindings(
  kbData: S.KeybindingsResponse,
  kbDraft: Record<string, { key: string; disabled: boolean }>,
  dryRun: boolean,
  resetAll: boolean,
): Promise<S.KeybindingsResponse> {
  const overrides = resetAll ? undefined : S.collectKeybindingOverrides(kbData, kbDraft);
  return adminPost<S.KeybindingsResponse>('/api/admin/store/keybindings', {
    packageId: kbData.packageId,
    overrides,
    resetAll,
    dryRun,
  });
}

export async function postPluginScriptOpts(args: {
  optForm: S.ScriptOptsForm;
  tapId: string;
  optDraft: Record<string, string>;
  optSavedDraft: Record<string, string>;
  optClearSecrets: Record<string, boolean>;
  isPro: boolean;
  overrideRev?: FileRevision;
}): Promise<{ noChanges?: boolean; next?: S.ScriptOptsForm; okMsg?: string; conflict?: OptConflictState }> {
  const { changedUpdates, clearList } = S.collectScriptOptsDelta(
    args.optForm,
    args.optDraft,
    args.optSavedDraft,
    args.optClearSecrets,
  );
  if (Object.keys(changedUpdates).length === 0 && clearList.length === 0 && !args.overrideRev) {
    return { noChanges: true, okMsg: translate('common.noChanges') };
  }
  try {
    const next = await adminPost<S.ScriptOptsForm>('/api/admin/store/script-opts', {
      packageId: args.optForm.packageId,
      tapId: args.tapId,
      scriptOptsName: args.optForm.scriptOptsName,
      updates: changedUpdates,
      clearSecrets: clearList.length > 0 ? clearList : undefined,
      expectedRevision: args.overrideRev || args.optForm.fileRevision,
    });
    const liveN = next.liveUpdatedWindows || 0;
    const secRestart = Boolean(next.secretSavedRequiresRestart);
    const okMsg =
      liveN > 0
        ? secRestart
          ? translate('store.optSaveLiveSecret', { n: liveN })
          : translate('store.optSaveLive', { n: liveN })
        : args.isPro
          ? translate('store.optSaveOk', {
              name: next.scriptOptsName,
              sec: next.hasSecrets ? translate('store.optSaveSec') : '',
            })
          : secRestart || next.hasSecrets
            ? translate('store.optSaveOfflineSecret')
            : translate('store.optSaveOffline');
    return { next, okMsg };
  } catch (e: unknown) {
    const err = e as { status?: number; body?: CASConflictPayload };
    if (err.status === 409 && err.body?.actualRevision) {
      return {
        conflict: {
          diskDiff: err.body.diskDiffFromExpected || '',
          actualRevision: err.body.actualRevision,
          secretsRedacted: err.body.secretsRedacted,
        },
      };
    }
    throw e;
  }
}

function resolveInitialOptTab(
  preferredTab: S.PluginOptTab | undefined,
  hasExt: boolean,
  allowScriptOptsTab: boolean,
  hasKbTab: boolean,
): S.PluginOptTab {
  if (preferredTab) {
    if (preferredTab !== 'settings' || allowScriptOptsTab) return preferredTab;
    return hasKbTab ? 'shortcuts' : hasExt ? 'ext' : 'settings';
  }
  if (hasExt) return 'ext';
  return !allowScriptOptsTab && hasKbTab ? 'shortcuts' : 'settings';
}

export async function fetchPluginOptSession(
  pkgId: string,
  tapId: string,
  lp: S.LockedPackage | undefined,
  isPro: boolean,
  preferredTab: S.PluginOptTab | undefined,
  openSeq: number,
  fallbackErr: string,
): Promise<{ session: S.PluginOptSession | null; error?: string }> {
  const hasExt = Boolean(lp?.extension);
  let scriptOptsErr = '';
  const [form, kb] = await Promise.all([
    adminGet<S.ScriptOptsForm>(
      `/api/admin/store/script-opts?packageId=${encodeURIComponent(pkgId)}&tap=${encodeURIComponent(tapId)}`,
    ).catch((e) => {
      scriptOptsErr = (e as Error).message || fallbackErr;
      return null;
    }),
    adminGet<S.KeybindingsResponse>(
      `/api/admin/store/keybindings?packageId=${encodeURIComponent(pkgId)}`,
    ).catch(() => null),
  ]);
  const hasKbTab = (kb?.bindings || []).length > 0;
  if (!form && !hasExt && !hasKbTab) return { session: null, error: scriptOptsErr || fallbackErr };
  const effectiveForm: S.ScriptOptsForm = form || {
    packageId: pkgId,
    scriptOptsName: lp?.scriptOptsName || '',
    confPath: '',
    fileRevision: { path: '', exists: false, mtimeUnixMilli: 0, sha256: '' },
    fields: [],
  };
  const allowScriptOptsTab =
    (effectiveForm.fields || []).length > 0 &&
    (!hasExt || isPro || !S.isSameExtensionConf(lp, effectiveForm.scriptOptsName));
  const tab = resolveInitialOptTab(preferredTab, hasExt, allowScriptOptsTab, hasKbTab);
  return { session: { form: effectiveForm, kb: kb || null, tab, openSeq } };
}

const defaultPresetForLocked = (lp: S.LockedPackage): string =>
  (lp.shaderPresets?.find((pr) => pr.default) ?? lp.shaderPresets?.[0])?.id ?? 'default';

const pkgHasShaderWhen = (lp: S.LockedPackage): boolean =>
  Boolean(
    lp.shaders?.some((s) => s.when) ||
      lp.shaderPresets?.some((pr) => pr.when || pr.shaders.some((s) => s.when)),
  );

export interface StoreInstalledTabProps {
  installedList: S.LockedPackage[];
  pkgById: Record<string, S.PackageManifest>;
  env: S.StoreEnv;
  shaderActiveMap: Record<string, string>;
  busy: boolean;
  onBusyChange: (busy: boolean) => void;
  onSetMessages: (err: string, ok: string) => void;
  onShaderActiveMapChange: (next: Record<string, string>) => void;
  onConfigure: (pkgId: string, preferredTab?: S.PluginOptTab) => void;
  onTogglePackage: (pkgId: string, enabled: boolean, displayLabel?: string) => void;
  onRequestPlan: (req: S.StorePlanRequest, title: string) => void;
}

function GlobalKeybindingsPanel(p: {
  globalKb: S.KeybindingsResponse;
  pkgById: Record<string, S.PackageManifest>;
  onEditPackage: (pluginId: string, tab: S.PluginOptTab) => void;
}) {
  const { locale, t } = useI18n();
  const { isPro } = useUiMode();
  return (
    <div class="card inset stack" style={{ gap: '8px' }}>
      <strong class="small">{isPro ? t('store.kbGlobalTitle') : t('store.simpleKbGlobalTitle')}</strong>
      {(p.globalKb.bindings || []).length === 0 ? (
        <div class="small muted">{t('store.kbEmpty')}</div>
      ) : (
        (p.globalKb.bindings || []).map((b, idx) => {
          const pkgMeta = p.pkgById[b.pluginId];
          const ownerLabel = !isPro && pkgMeta ? S.pickPkgText(pkgMeta, locale).name : b.pluginId;
          return (
            <div
              key={`${b.pluginId}:${b.command}:${idx}`}
              class="stack"
              style={{ padding: '6px 0', borderBottom: '1px solid var(--border)', gap: '4px' }}
            >
              <div class="row between" style={{ gap: '8px', flexWrap: 'wrap' }}>
                <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
                  <code class="badge" style={{ fontFamily: 'monospace' }}>
                    {b.disabled ? '—' : formatMpvKeyDisplay(b.effectiveKey)}
                  </code>
                  <strong>{S.cleanBindingLabel(b, locale)}</strong>
                  <span class="small muted">({ownerLabel})</span>
                  {isPro && (
                    <span class="badge">
                      {b.source === 'script-opt' ? t('store.kbSourceOpt') : t('store.kbSourceInput')}
                    </span>
                  )}
                  {b.mode === 'hold' && <span class="badge ok">{t('store.kbHoldBadge')}</span>}
                </div>
                <button
                  type="button"
                  class="small"
                  onClick={() =>
                    p.onEditPackage(b.pluginId, b.source === 'script-opt' ? 'settings' : 'shortcuts')
                  }
                >
                  {t('store.kbEditPkg')}
                </button>
              </div>
              {b.conflicts && b.conflicts.length > 0 && (
                <div class="banner err small" role="alert" style={{ padding: '4px 8px' }}>
                  {b.conflicts.map((c, ci) => {
                    const ownerPkg = !isPro ? p.pkgById[c.owner] : undefined;
                    return (
                      <div key={ci}>
                        {c.source === 'user-input-conf'
                          ? t('store.kbConflictUser', { cmd: c.command || '' })
                          : t('store.kbConflictPlugin', {
                              owner: ownerPkg ? S.pickPkgText(ownerPkg, locale).name : c.owner,
                            })}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          );
        })
      )}
    </div>
  );
}

function InstalledShaderPresetRow({
  lp,
  displayLabel,
  activePreset,
  busy,
  onSwitchShaderPreset,
}: {
  lp: S.LockedPackage;
  displayLabel: string;
  activePreset: string;
  busy: boolean;
  onSwitchShaderPreset: (pkgId: string, presetId: string) => void;
}) {
  const { locale, t } = useI18n();
  const hasShaders = Boolean(
    (lp.shaders && lp.shaders.length > 0) || (lp.shaderPresets && lp.shaderPresets.length > 0),
  );
  if (!hasShaders || lp.status !== 'enabled') return null;

  const shaderChoices: Array<{ id: string; label: string }> = [
    { id: 'off', label: t('store.shaderOff') },
    ...(lp.shaderPresets && lp.shaderPresets.length > 0
      ? lp.shaderPresets.map((pr) => ({
          id: pr.id,
          label: pickLocalizedField(pr.label, pr.l10n, 'label', locale),
        }))
      : [{ id: 'default', label: t('store.shaderDefault') }]),
  ];
  const ariaLabel = `${displayLabel} ${t('store.shaderPresetLabel')}`;

  return (
    <div
      class="row between"
      style={{ paddingTop: '8px', borderTop: '1px solid var(--border)', gap: '8px', flexWrap: 'wrap' }}
    >
      <div class="row small" style={{ gap: '6px' }}>
        <span class="muted">{t('store.shaderPresetLabel')}</span>
        {pkgHasShaderWhen(lp) && <span class="badge">{t('store.shaderAutoRes')}</span>}
      </div>
      {shaderChoices.length <= 4 ? (
        <fieldset class="seg-group" aria-label={ariaLabel}>
          {shaderChoices.map((ch) => (
            <button
              key={ch.id}
              type="button"
              aria-pressed={activePreset === ch.id ? 'true' : 'false'}
              disabled={busy}
              class={`seg-btn ${activePreset === ch.id ? 'active' : ''}`}
              style={{ padding: '4px 10px', fontSize: '12.5px' }}
              onClick={() => onSwitchShaderPreset(lp.id, ch.id)}
            >
              {ch.label}
            </button>
          ))}
        </fieldset>
      ) : (
        <select
          aria-label={ariaLabel}
          style={{ width: 'auto', minWidth: '180px' }}
          disabled={busy}
          value={activePreset}
          onChange={(e) => onSwitchShaderPreset(lp.id, (e.target as HTMLSelectElement).value)}
        >
          {shaderChoices.map((ch) => (
            <option key={ch.id} value={ch.id}>
              {ch.label}
            </option>
          ))}
        </select>
      )}
    </div>
  );
}

function resolveInstalledUpgrade(
  lp: S.LockedPackage,
  pkgMeta: S.PackageManifest | undefined,
  env: S.StoreEnv,
  t: (key: 'store.requiresMpv', vars?: { ver: string }) => string,
) {
  const sameTap = !lp.sourceId || !env.activeTapId || lp.sourceId === env.activeTapId;
  if (!pkgMeta || !sameTap || !S.isNewerSemVer(pkgMeta.version, lp.version)) return null;
  const mpvTooOld = S.isMpvTooOldForPackage(pkgMeta, env.mpvVersion);
  const platformOk = !env.previewOnly && S.hasInstallableArtifact(pkgMeta, env.os, env.arch);
  const requiresMpvLabel =
    mpvTooOld && pkgMeta.minMpvVersion ? t('store.requiresMpv', { ver: pkgMeta.minMpvVersion }) : '';
  return {
    targetVersion: pkgMeta.version,
    disabled: Boolean(env.expired) || mpvTooOld || !platformOk,
    requiresMpvLabel,
  };
}

function InstalledPackageCard(p: {
  lp: S.LockedPackage;
  pkgMeta?: S.PackageManifest;
  pkgById: Record<string, S.PackageManifest>;
  env: S.StoreEnv;
  activePreset: string;
  busy: boolean;
  onConfigure: (pkgId: string) => void;
  onTogglePackage: (pkgId: string, enabled: boolean, displayLabel?: string) => void;
  onUpgrade: (pkgId: string, displayLabel: string) => void;
  onRemove: (pkgId: string, displayLabel: string) => void;
  onSwitchShaderPreset: (pkgId: string, presetId: string) => void;
}) {
  const { locale, t } = useI18n();
  const { isPro } = useUiMode();
  const { lp, pkgMeta, pkgById, env } = p;
  const displayLabel = S.pickLockedName(lp, pkgMeta, lp.id, locale);
  const canConfig = S.hasConfigurableOptions(lp, pkgMeta);
  const upgrade = resolveInstalledUpgrade(lp, pkgMeta, env, t);

  const metaParts: string[] = [];
  if (isPro) metaParts.push(t('store.ownedFiles', { count: lp.files?.length || 0 }));
  if (lp.requiredBy && lp.requiredBy.length > 0) {
    const reqNames = lp.requiredBy.map((rid) => {
      const meta = !isPro ? pkgById[rid] : undefined;
      return meta ? S.pickPkgText(meta, locale).name : rid;
    });
    metaParts.push(t('store.requiredBy', { list: reqNames.join(', ') }));
  }
  if (lp.extension) metaParts.push(t('store.liveExtHint'));

  return (
    <div class="card inset stack" style={{ gap: '8px' }}>
      <div class="row between" style={{ gap: '10px', flexWrap: 'wrap', alignItems: 'flex-start' }}>
        <div class="stack" style={{ gap: '4px', flex: '1 1 320px', minWidth: 0 }}>
          <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
            {pkgMeta && <CategoryIcon category={pkgMeta.category} size={15} />}
            <strong>{displayLabel}</strong>
            {isPro && displayLabel !== lp.id && <code class="small muted">{lp.id}</code>}
            <span class="small muted">v{lp.version}</span>
            {upgrade && <span class="badge accent">→ v{upgrade.targetVersion}</span>}
            {upgrade?.requiresMpvLabel && <span class="badge warn">{upgrade.requiresMpvLabel}</span>}
            <span class={lp.status === 'enabled' ? 'badge ok' : 'badge warn'}>
              {lp.status === 'enabled' ? t('common.enabled') : t('common.disabled')}
            </span>
            {isPro && <span class="badge">{lp.installReason}</span>}
            {isPro && lp.sourceId && <span class="badge">{lp.sourceId}</span>}
            {isPro && lp.extension && <span class="badge ok">L3 {lp.extension.protocol}</span>}
            {isPro &&
              (lp.provides || []).map((s) => (
                <span key={s} class="badge">
                  {s}
                </span>
              ))}
          </div>
          {metaParts.length > 0 && <div class="small muted">{metaParts.join(' · ')}</div>}
        </div>
        <div class="row" style={{ gap: '6px', flexShrink: 0 }}>
          {upgrade && (
            <button
              type="button"
              class="primary"
              disabled={p.busy || upgrade.disabled}
              title={upgrade.requiresMpvLabel || undefined}
              onClick={() => p.onUpgrade(lp.id, displayLabel)}
            >
              {t('store.btnUpgrade')}
            </button>
          )}
          {canConfig && (
            <button type="button" disabled={p.busy} onClick={() => p.onConfigure(lp.id)}>
              {isPro
                ? lp.extension
                  ? t('store.btnConfig')
                  : t('store.btnL1L2')
                : t('store.simpleBtnConfig')}
            </button>
          )}
          <button
            type="button"
            disabled={p.busy}
            onClick={() => p.onTogglePackage(lp.id, lp.status !== 'enabled', displayLabel)}
          >
            {lp.status === 'enabled' ? t('store.actionDisable') : t('store.actionEnable')}
          </button>
          <button
            type="button"
            class="danger"
            disabled={p.busy}
            onClick={() => p.onRemove(lp.id, displayLabel)}
          >
            {t('store.actionRemove')}
          </button>
        </div>
      </div>

      <InstalledShaderPresetRow
        lp={lp}
        displayLabel={displayLabel}
        activePreset={p.activePreset}
        busy={p.busy}
        onSwitchShaderPreset={p.onSwitchShaderPreset}
      />
    </div>
  );
}

export function StoreInstalledTab(p: StoreInstalledTabProps) {
  const { t } = useI18n();
  const { isPro } = useUiMode();
  const [globalKb, setGlobalKb] = useState<S.KeybindingsResponse | null>(null);

  const switchShaderPreset = async (packageId: string, presetId: string) => {
    p.onBusyChange(true);
    p.onSetMessages('', '');
    try {
      const res = await adminPost<{
        ok: boolean;
        active: Record<string, string>;
        liveUpdatedWindows?: number;
      }>('/api/admin/store/shader-presets', { packageId, presetId });
      p.onShaderActiveMapChange(res.active || {});
      const n = res.liveUpdatedWindows || 0;
      p.onSetMessages('', n > 0 ? t('store.shaderSavedLive', { n }) : t('store.shaderSavedOffline'));
    } catch (e) {
      p.onSetMessages((e as Error).message || t('store.applyErr'), '');
    } finally {
      p.onBusyChange(false);
    }
  };

  const openGlobalKeybindings = async () => {
    if (globalKb) {
      setGlobalKb(null);
      return;
    }
    p.onBusyChange(true);
    p.onSetMessages('', '');
    try {
      setGlobalKb(await adminGet<S.KeybindingsResponse>('/api/admin/store/keybindings'));
    } catch (e) {
      p.onSetMessages((e as Error).message || t('store.optLoadErr'), '');
    } finally {
      p.onBusyChange(false);
    }
  };

  return (
    <div class="card stack">
      <div class="row between">
        <h3 style={{ margin: 0 }}>{t('store.installedHeading', { count: p.installedList.length })}</h3>
        {p.installedList.length > 0 && (
          <button
            type="button"
            aria-expanded={globalKb ? 'true' : 'false'}
            disabled={p.busy}
            onClick={() => void openGlobalKeybindings()}
          >
            {globalKb ? t('common.close') : t('store.kbGlobalBtn')}
          </button>
        )}
      </div>

      {globalKb && (
        <GlobalKeybindingsPanel
          globalKb={globalKb}
          pkgById={p.pkgById}
          onEditPackage={(pluginId, tab) => {
            setGlobalKb(null);
            p.onConfigure(pluginId, tab);
          }}
        />
      )}

      {p.installedList.length === 0 ? (
        <div class="muted small">{isPro ? t('store.installedEmpty') : t('store.simpleInstalledEmpty')}</div>
      ) : (
        p.installedList.map((lp) => (
          <InstalledPackageCard
            key={lp.id}
            lp={lp}
            pkgMeta={p.pkgById[lp.id]}
            pkgById={p.pkgById}
            env={p.env}
            activePreset={p.shaderActiveMap[lp.id] || defaultPresetForLocked(lp)}
            busy={p.busy}
            onConfigure={(pkgId) => p.onConfigure(pkgId)}
            onTogglePackage={p.onTogglePackage}
            onUpgrade={(pkgId, label) => p.onRequestPlan({ packages: [pkgId] }, label)}
            onRemove={(pkgId, label) => p.onRequestPlan({ removePackageId: pkgId }, label)}
            onSwitchShaderPreset={(pkgId, presetId) => void switchShaderPreset(pkgId, presetId)}
          />
        ))
      )}
    </div>
  );
}

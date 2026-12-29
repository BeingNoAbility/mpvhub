import { useMemo, useState } from 'preact/hooks';
import { pickLocalizedField, useI18n } from '../../i18n';
import { adminGet } from '../api';
import { useUiMode } from '../uiMode';
import {
  hasInstallableArtifact,
  type PackageManifest,
  pickPkgText,
  type StoreEnv,
  type StorePlanRequest,
} from './storeHelpers';

export interface RecipeSpec {
  id: string;
  name: string;
  description: string;
  l10n?: Record<string, { name?: string; description?: string }>;
  packages: string[];
  options?: Record<string, string>;
  osOptions?: Record<string, Record<string, string>>;
  scriptOptsDefaults?: Record<string, Record<string, string>>;
  shaderPresets?: Record<string, string>;
}

function pickRecipeText(rec: RecipeSpec, locale: string): { name: string; description: string } {
  return {
    name: pickLocalizedField(rec.name, rec.l10n, 'name', locale),
    description: pickLocalizedField(rec.description, rec.l10n, 'description', locale),
  };
}

const RECIPE_ORDER: Record<string, number> = {
  'mpvhub-essentials': 0,
  'minimal-modern': 1,
  'anime-danmaku': 2,
  'cinema-hdr': 3,
  'laptop-eco': 4,
  'language-learning': 5,
  'bedtime-cozy': 6,
};

function recipeMoodClass(id: string): string {
  if (id.includes('anime')) return 'mood-anime';
  if (id.includes('cinema') || id.includes('hdr')) return 'mood-cinema';
  if (id.includes('laptop') || id.includes('eco')) return 'mood-laptop';
  if (id.includes('minimal') || id.includes('modern')) return 'mood-minimal';
  if (id.includes('language')) return 'mood-language';
  if (id.includes('bedtime') || id.includes('cozy')) return 'mood-bedtime';
  return 'mood-essentials';
}

export interface StoreRecipesTabProps {
  rawRecipes: RecipeSpec[];
  pkgById: Record<string, PackageManifest>;
  env: StoreEnv;
  busy: boolean;
  onBusyChange: (busy: boolean) => void;
  onError: (msg: string) => void;
  onRequestPlan: (req: StorePlanRequest, title: string) => void;
  onApplyOptions?: (opts: Record<string, string>, reason: string) => void;
}

function ShareCodeCard(p: {
  busy: boolean;
  expired?: boolean;
  onBusyChange: (busy: boolean) => void;
  onError: (msg: string) => void;
  onRequestPlan: (req: StorePlanRequest, title: string) => void;
}) {
  const { t } = useI18n();
  const [exportedCode, setExportedCode] = useState('');
  const [exportedBytes, setExportedBytes] = useState(0);
  const [shareCopied, setShareCopied] = useState(false);
  const [importCode, setImportCode] = useState('');

  const exportShareCode = async () => {
    p.onBusyChange(true);
    p.onError('');
    setShareCopied(false);
    try {
      const res = await adminGet<{ code: string; byteLen: number }>('/api/admin/store/share/export');
      setExportedCode(res.code);
      setExportedBytes(res.byteLen);
    } catch (e) {
      p.onError((e as Error).message);
    } finally {
      p.onBusyChange(false);
    }
  };

  const copyShareCode = () => {
    if (!exportedCode) return;
    const markCopied = () => {
      setShareCopied(true);
      window.setTimeout(() => setShareCopied(false), 1800);
    };
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(exportedCode).then(markCopied);
      return;
    }
    const ta = document.createElement('textarea');
    ta.value = exportedCode;
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    document.body.removeChild(ta);
    markCopied();
  };

  return (
    <div class="card stack">
      <div class="row between" style={{ flexWrap: 'wrap', gap: '8px' }}>
        <div>
          <strong>{t('store.shareTitle')}</strong>
          <div class="small muted">{t('store.shareDesc')}</div>
        </div>
        <button type="button" disabled={p.busy} onClick={() => void exportShareCode()}>
          {t('store.shareExportBtn')}
        </button>
      </div>
      {exportedCode && (
        <div class="stack" style={{ gap: '4px' }}>
          <span class="small muted">{t('store.shareExported', { bytes: exportedBytes })}</span>
          <div class="row" style={{ gap: '8px' }}>
            <input
              type="text"
              aria-label={t('store.shareTitle')}
              readOnly
              value={exportedCode}
              onClick={(e) => (e.target as HTMLInputElement).select()}
              style={{ flex: 1, fontFamily: 'monospace', fontSize: '12px' }}
            />
            <button type="button" onClick={copyShareCode}>
              {shareCopied ? t('common.copied') : t('common.copy')}
            </button>
          </div>
        </div>
      )}
      <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
        <input
          type="text"
          aria-label={t('store.shareImportPlaceholder')}
          placeholder={t('store.shareImportPlaceholder')}
          value={importCode}
          onInput={(e) => setImportCode((e.target as HTMLInputElement).value)}
          style={{ flex: 1, minWidth: '240px', fontFamily: 'monospace', fontSize: '12px' }}
        />
        <button
          type="button"
          class="primary"
          disabled={p.busy || !importCode.trim() || Boolean(p.expired)}
          onClick={() => p.onRequestPlan({ shareCode: importCode.trim() }, t('store.shareTitle'))}
        >
          {t('store.shareImportBtn')}
        </button>
      </div>
    </div>
  );
}

function RecipeDetailsDisclosure({
  rec,
  pkgById,
  osName,
  isPro,
  optEntries,
  scriptOptEntries,
}: {
  rec: RecipeSpec;
  pkgById: Record<string, PackageManifest>;
  osName: string;
  isPro: boolean;
  optEntries: Array<[string, string]>;
  scriptOptEntries: Array<{ pkgId: string; pkgLabel: string; key: string; val: string }>;
}) {
  const { locale, t } = useI18n();
  const totalOptCount = optEntries.length + scriptOptEntries.length;
  const detailsLabel =
    totalOptCount > 0
      ? isPro
        ? t('store.recipeToggleDetailsPro', { pkgs: rec.packages.length, opts: totalOptCount })
        : t('store.simpleRecipeToggleDetails', { pkgs: rec.packages.length, opts: totalOptCount })
      : t('store.recipeTogglePkgsOnly', { pkgs: rec.packages.length });

  return (
    <details class="disclosure recipe-details">
      <summary>{detailsLabel}</summary>
      <div class="stack" style={{ gap: '10px', marginTop: '8px' }}>
        <div>
          <div class="small muted" style={{ marginBottom: '5px' }}>
            {isPro ? t('store.recipeIncludes') : t('store.simpleRecipeIncludes')}
          </div>
          <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
            {rec.packages.map((pid) => {
              const meta = !isPro ? pkgById[pid] : undefined;
              return (
                <span key={pid} class="badge">
                  {meta ? pickPkgText(meta, locale).name : pid}
                </span>
              );
            })}
          </div>
        </div>
        {optEntries.length > 0 && (
          <div>
            <div class="small muted" style={{ marginBottom: '4px' }}>
              {isPro ? t('store.recipeOpts', { os: osName }) : t('store.simpleRecipeOptsHeading')}
            </div>
            <div
              class="small"
              style={{
                background: 'var(--panel-inset)',
                borderRadius: '8px',
                padding: '8px 10px',
                fontFamily: 'monospace',
              }}
            >
              {optEntries.map(([k, v]) => (
                <div key={k}>
                  {k}={v}
                </div>
              ))}
            </div>
          </div>
        )}
        {scriptOptEntries.length > 0 && (
          <div>
            <div class="small muted" style={{ marginBottom: '4px' }}>
              {t('store.recipeScriptOpts')}
            </div>
            <div
              class="small"
              style={{
                background: 'var(--panel-inset)',
                borderRadius: '8px',
                padding: '8px 10px',
                fontFamily: 'monospace',
              }}
            >
              {scriptOptEntries.map((entry) => (
                <div key={`${entry.pkgId}:${entry.key}`}>
                  {entry.pkgLabel}: {entry.key}={entry.val}
                </div>
              ))}
            </div>
          </div>
        )}
      </div>
    </details>
  );
}

function collectRecipeScriptOptEntries(
  rec: RecipeSpec,
  pkgById: Record<string, PackageManifest>,
  locale: string,
  isPro: boolean,
): Array<{ pkgId: string; pkgLabel: string; key: string; val: string }> {
  const entries: Array<{ pkgId: string; pkgLabel: string; key: string; val: string }> = [];
  for (const [pid, kv] of Object.entries(rec.scriptOptsDefaults || {})) {
    const meta = !isPro ? pkgById[pid] : undefined;
    const pkgLabel = meta ? pickPkgText(meta, locale).name : pid;
    for (const [k, v] of Object.entries(kv || {})) {
      entries.push({ pkgId: pid, pkgLabel, key: k, val: v });
    }
  }
  return entries;
}

function RecipeCard(p: {
  rec: RecipeSpec;
  pkgById: Record<string, PackageManifest>;
  env: StoreEnv;
  busy: boolean;
  onRequestPlan: (req: StorePlanRequest, title: string) => void;
  onApplyOptions?: (opts: Record<string, string>, reason: string) => void;
}) {
  const { locale, t } = useI18n();
  const { isPro } = useUiMode();
  const { rec, pkgById, env } = p;
  const loc = pickRecipeText(rec, locale);
  const mergedOpts = { ...(rec.options || {}), ...(rec.osOptions?.[env.os || 'linux'] || {}) };
  const optEntries = Object.entries(mergedOpts);
  const scriptOptEntries = collectRecipeScriptOptEntries(rec, pkgById, locale, isPro);
  const recipeReady =
    !env.previewOnly &&
    rec.packages.every((pid) => {
      const pkg = pkgById[pid];
      return Boolean(pkg && hasInstallableArtifact(pkg, env.os, env.arch));
    });

  return (
    <div class="card recipe-card stack" style={{ justifyContent: 'space-between', gap: '12px' }}>
      <div class={`recipe-ribbon ${recipeMoodClass(rec.id)}`} aria-hidden="true" />
      <div class="stack" style={{ gap: '8px' }}>
        <div class="row between" style={{ gap: '8px' }}>
          <h3 style={{ margin: 0 }}>{loc.name}</h3>
          <div class="row" style={{ gap: '6px' }}>
            {isPro && <span class="badge">{rec.id}</span>}
            <span class="badge">{t('store.recipePkgCount', { count: rec.packages.length })}</span>
          </div>
        </div>
        <div class="small muted">{loc.description}</div>
        <RecipeDetailsDisclosure
          rec={rec}
          pkgById={pkgById}
          osName={env.os || 'linux'}
          isPro={isPro}
          optEntries={optEntries}
          scriptOptEntries={scriptOptEntries}
        />
      </div>
      <div class="row between" style={{ paddingTop: '8px', borderTop: '1px solid var(--border)' }}>
        <span class="small muted">{isPro ? t('store.recipeSafety') : t('store.simpleRecipeSafety')}</span>
        {recipeReady ? (
          <button
            type="button"
            class="primary"
            disabled={p.busy || Boolean(env.expired)}
            onClick={() => p.onRequestPlan({ recipeId: rec.id }, loc.name)}
          >
            {isPro ? t('store.recipeApply') : t('store.simpleRecipeApply')}
          </button>
        ) : (
          <div class="row" style={{ gap: '6px' }}>
            {p.onApplyOptions && optEntries.length > 0 && (
              <button
                type="button"
                class="small"
                disabled={p.busy}
                onClick={() => p.onApplyOptions?.(mergedOpts, `recipe-opts:${rec.id}`)}
              >
                {isPro ? t('store.recipeApplyOptsOnly') : t('store.simpleRecipeApplyOptsOnly')}
              </button>
            )}
            <span class="badge">
              {env.previewOnly
                ? t('store.recipeOffline')
                : t('store.recipeUnavailable', { os: env.os || 'os', arch: env.arch || 'arch' })}
            </span>
          </div>
        )}
      </div>
    </div>
  );
}

export function StoreRecipesTab(p: StoreRecipesTabProps) {
  const { isPro } = useUiMode();
  const recipes = useMemo(
    () =>
      [...p.rawRecipes].sort((a, b) => {
        const oA = RECIPE_ORDER[a.id] ?? 99;
        const oB = RECIPE_ORDER[b.id] ?? 99;
        return oA !== oB ? oA - oB : a.id.localeCompare(b.id);
      }),
    [p.rawRecipes],
  );

  return (
    <div class="stack" role="tabpanel">
      {isPro && (
        <ShareCodeCard
          busy={p.busy}
          expired={p.env.expired}
          onBusyChange={p.onBusyChange}
          onError={p.onError}
          onRequestPlan={p.onRequestPlan}
        />
      )}
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(auto-fill, minmax(min(100%, 340px), 1fr))',
          gap: '12px',
          alignItems: 'start',
        }}
      >
        {recipes.map((rec) => (
          <RecipeCard
            key={rec.id}
            rec={rec}
            pkgById={p.pkgById}
            env={p.env}
            busy={p.busy}
            onRequestPlan={p.onRequestPlan}
            onApplyOptions={p.onApplyOptions}
          />
        ))}
      </div>
    </div>
  );
}

import { useMemo } from 'preact/hooks';
import { useI18n } from '../../i18n';
import { CategoryIcon } from '../../shared/Icons';
import { handleTabListKeyDown } from '../../shared/types';
import { useUiMode } from '../uiMode';
import {
  capabilityLabel,
  hasConfigurableOptions,
  hasInstallableArtifact,
  isMpvTooOldForPackage,
  isNewerSemVer,
  type LockedPackage,
  type PackageManifest,
  pickPkgText,
  type StoreEnv,
  type StorePlanRequest,
} from './storeHelpers';

const CATEGORY_ORDER: Record<string, number> = {
  ui: 0,
  extension: 1,
  script: 2,
  shader: 3,
  font: 4,
};

export interface StoreCatalogTabProps {
  packages: PackageManifest[];
  lockedMap: Record<string, LockedPackage>;
  env: StoreEnv;
  mpvVersion?: string;
  category: string;
  query: string;
  loading: boolean;
  busy: boolean;
  onCategoryChange: (cat: string) => void;
  onQueryChange: (q: string) => void;
  onConfigure: (pkgId: string) => void;
  onRequestPlan: (req: StorePlanRequest, title: string) => void;
}

function CatalogPackageProMeta({ pkg }: { pkg: PackageManifest }) {
  const { t } = useI18n();
  const caps = pkg.capabilities || [];
  return (
    <>
      <div class="row" style={{ gap: '5px', flexWrap: 'wrap' }}>
        {caps.length === 0 && <span class="badge ok">{t('store.capPure')}</span>}
        {caps.map((c) => {
          const r = capabilityLabel(c);
          return (
            <span key={c} class={r.cls}>
              {r.text}
            </span>
          );
        })}
        {pkg.extension && <span class="badge accent">L3 {pkg.extension.protocol}</span>}
        {(pkg.provides || []).map((slot) => (
          <span key={slot} class="badge">
            {slot}
          </span>
        ))}
        {pkg.shaderPresets && pkg.shaderPresets.length > 0 ? (
          <span class="badge">{pkg.shaderPresets.length} presets</span>
        ) : (
          (pkg.shaders || []).map((sh) => (
            <span key={sh.path} class="badge">
              {sh.stage}
            </span>
          ))
        )}
      </div>
      {pkg.requires && pkg.requires.length > 0 && (
        <div class="small muted">{t('store.requires', { list: pkg.requires.join(', ') })}</div>
      )}
      {pkg.conflicts && pkg.conflicts.length > 0 && (
        <div class="small muted">{t('store.conflicts', { list: pkg.conflicts.join(', ') })}</div>
      )}
      {pkg.recommends && pkg.recommends.length > 0 && (
        <div class="small muted">{t('store.recommends', { list: pkg.recommends.join(', ') })}</div>
      )}
    </>
  );
}

function CatalogUnavailableAction({
  pkg,
  unavailableLabel,
}: {
  pkg: PackageManifest;
  unavailableLabel: string;
}) {
  const { t } = useI18n();
  return (
    <>
      <span class="badge">{unavailableLabel}</span>
      {pkg.homepage && /^https?:\/\//i.test(pkg.homepage) && (
        <a
          href={pkg.homepage}
          target="_blank"
          rel="noopener noreferrer"
          class="small"
          style={{ color: 'var(--accent-soft)', textDecoration: 'none' }}
        >
          {t('store.viewUpstream')} ↗
        </a>
      )}
    </>
  );
}

function CatalogInstallAction(p: {
  pkg: PackageManifest;
  locName: string;
  env: StoreEnv;
  mpvVersion?: string;
  canUpgrade: boolean;
  busy: boolean;
  onRequestPlan: (req: StorePlanRequest, title: string) => void;
}) {
  const { t } = useI18n();
  const { pkg, env } = p;
  const hasAnyArt = Boolean(pkg.artifacts && pkg.artifacts.length > 0);
  const installable = !env.previewOnly && hasInstallableArtifact(pkg, env.os, env.arch);
  const mpvTooOld = isMpvTooOldForPackage(pkg, p.mpvVersion);
  const requiresMpvLabel =
    mpvTooOld && pkg.minMpvVersion ? t('store.requiresMpv', { ver: pkg.minMpvVersion }) : '';
  const unavailableLabel = env.previewOnly
    ? t('store.offlinePreview')
    : !hasAnyArt
      ? t('store.pendingRelease')
      : t('store.unsupportedPlatform', { os: env.os || 'os', arch: env.arch || 'arch' });

  return (
    <>
      {requiresMpvLabel && <span class="badge warn">{requiresMpvLabel}</span>}
      {installable ? (
        <button
          type="button"
          class="primary"
          disabled={p.busy || Boolean(env.expired) || mpvTooOld}
          title={requiresMpvLabel || undefined}
          onClick={() => p.onRequestPlan({ packages: [pkg.id] }, p.locName)}
        >
          {p.canUpgrade ? t('store.btnUpgrade') : t('store.btnInstall')}
        </button>
      ) : (
        <CatalogUnavailableAction pkg={pkg} unavailableLabel={unavailableLabel} />
      )}
    </>
  );
}

function CatalogPackageFooter(p: {
  pkg: PackageManifest;
  locName: string;
  locked?: LockedPackage;
  env: StoreEnv;
  mpvVersion?: string;
  isPro: boolean;
  busy: boolean;
  onConfigure: (pkgId: string) => void;
  onRequestPlan: (req: StorePlanRequest, title: string) => void;
}) {
  const { t } = useI18n();
  const { pkg, locked, env, isPro } = p;
  const sameTap = !locked?.sourceId || !env.activeTapId || locked.sourceId === env.activeTapId;
  const canUpgrade = Boolean(locked && sameTap && isNewerSemVer(pkg.version, locked.version));

  return (
    <div class="row between" style={{ paddingTop: '8px', borderTop: '1px solid var(--border)' }}>
      {locked ? (
        <span class={locked.status === 'enabled' ? 'badge ok' : 'badge warn'}>
          {locked.status === 'enabled'
            ? t('store.installedBadge', { ver: locked.version })
            : t('store.disabledBadge', { ver: locked.version })}
        </span>
      ) : (
        <span class="small muted">{t('store.notInstalled')}</span>
      )}
      <div class="row" style={{ gap: '6px' }}>
        {locked && hasConfigurableOptions(locked, pkg) && (
          <button type="button" disabled={p.busy} onClick={() => p.onConfigure(pkg.id)}>
            {isPro ? t('store.btnConfig') : t('store.simpleBtnConfig')}
          </button>
        )}
        {(!locked || canUpgrade) && (
          <CatalogInstallAction
            pkg={pkg}
            locName={p.locName}
            env={env}
            mpvVersion={p.mpvVersion}
            canUpgrade={canUpgrade}
            busy={p.busy}
            onRequestPlan={p.onRequestPlan}
          />
        )}
      </div>
    </div>
  );
}

function CatalogPackageCard(p: {
  pkg: PackageManifest;
  locked?: LockedPackage;
  env: StoreEnv;
  mpvVersion?: string;
  busy: boolean;
  onConfigure: (pkgId: string) => void;
  onRequestPlan: (req: StorePlanRequest, title: string) => void;
}) {
  const { locale } = useI18n();
  const { isPro } = useUiMode();
  const { pkg } = p;
  const loc = pickPkgText(pkg, locale);

  return (
    <div class="card stack" style={{ justifyContent: 'space-between', gap: '12px' }}>
      <div class="stack" style={{ gap: '8px' }}>
        <div class="row between" style={{ flexWrap: 'nowrap', alignItems: 'flex-start', gap: '10px' }}>
          <div class="row" style={{ gap: '10px', flexWrap: 'nowrap', minWidth: 0 }}>
            <CategoryIcon category={pkg.category} size={16} />
            <div style={{ minWidth: 0 }}>
              <strong style={{ display: 'block', lineHeight: 1.3 }}>{loc.name}</strong>
              {isPro && (
                <div class="small muted">
                  <code>{pkg.id}</code>
                  {pkg.license ? ` · ${pkg.license}` : ''}
                </div>
              )}
            </div>
          </div>
          <span class="small muted" style={{ whiteSpace: 'nowrap', flexShrink: 0 }}>
            v{pkg.version}
          </span>
        </div>
        <div class="small muted" style={{ color: 'var(--text)', opacity: 0.86 }}>
          {loc.summary}
        </div>
        {isPro && <CatalogPackageProMeta pkg={pkg} />}
      </div>
      <CatalogPackageFooter
        pkg={pkg}
        locName={loc.name}
        locked={p.locked}
        env={p.env}
        mpvVersion={p.mpvVersion}
        isPro={isPro}
        busy={p.busy}
        onConfigure={p.onConfigure}
        onRequestPlan={p.onRequestPlan}
      />
    </div>
  );
}

export function StoreCatalogTab(p: StoreCatalogTabProps) {
  const { locale, t } = useI18n();
  const { isPro } = useUiMode();
  const mpvVersion = p.mpvVersion ?? p.env.mpvVersion;

  const filteredPackages = useMemo(() => {
    const q = p.query.trim().toLowerCase();
    const list = p.packages.filter((pkg) => {
      if (p.category !== 'all' && pkg.category !== p.category) return false;
      if (!q) return true;
      const loc = pickPkgText(pkg, locale);
      const hay =
        `${pkg.id} ${pkg.name} ${loc.name} ${pkg.summary} ${loc.summary} ${(pkg.provides || []).join(' ')}`.toLowerCase();
      return hay.includes(q);
    });
    const availRank = (pkg: PackageManifest) => {
      if (
        !p.env.previewOnly &&
        hasInstallableArtifact(pkg, p.env.os, p.env.arch) &&
        !isMpvTooOldForPackage(pkg, mpvVersion)
      ) {
        return 0;
      }
      return pkg.artifacts && pkg.artifacts.length > 0 ? 1 : 2;
    };
    const catRank = (pkg: PackageManifest) => CATEGORY_ORDER[pkg.category] ?? 5;
    const subRank = (pkg: PackageManifest) =>
      (pkg.provides || []).includes('slot:osc') ? 0 : pkg.id.startsWith('mpvhub/') ? 1 : 2;
    return [...list].sort(
      (a, b) =>
        availRank(a) - availRank(b) ||
        catRank(a) - catRank(b) ||
        subRank(a) - subRank(b) ||
        a.id.localeCompare(b.id),
    );
  }, [p.packages, p.category, p.query, locale, p.env.previewOnly, p.env.os, p.env.arch, mpvVersion]);

  const catEntries: Array<[string, string]> = (
    [
      ['all', t('store.catAll')],
      ['ui', t('store.catUi')],
      ['extension', isPro ? t('store.catExt') : t('store.simpleCatExt')],
      ['script', isPro ? t('store.catScript') : t('store.simpleCatScript')],
      ['shader', isPro ? t('store.catShader') : t('store.simpleCatShader')],
      ['font', t('store.catFont')],
    ] as Array<[string, string]>
  ).filter(([k]) => k === 'all' || p.packages.some((pkg) => pkg.category === k));
  const catIds = catEntries.map(([k]) => k);

  return (
    <div class="stack" role="tabpanel">
      <div class="card row between" style={{ flexWrap: 'wrap', gap: '8px', padding: '12px 16px' }}>
        <div class="row" role="tablist" style={{ flexWrap: 'wrap', gap: '6px' }}>
          {catEntries.map(([k, label]) => (
            <button
              key={k}
              type="button"
              role="tab"
              aria-selected={p.category === k ? 'true' : 'false'}
              class={p.category === k ? 'primary' : 'ghost'}
              style={{ padding: '5px 10px', fontSize: '12.5px' }}
              onClick={() => p.onCategoryChange(k)}
              onKeyDown={(e) => handleTabListKeyDown(e, catIds, p.category, p.onCategoryChange)}
            >
              {label}
            </button>
          ))}
        </div>
        <input
          type="search"
          aria-label={isPro ? t('store.searchPlaceholder') : t('store.simpleSearchPlaceholder')}
          placeholder={isPro ? t('store.searchPlaceholder') : t('store.simpleSearchPlaceholder')}
          value={p.query}
          onInput={(e) => p.onQueryChange((e.target as HTMLInputElement).value)}
          style={{ maxWidth: '260px' }}
        />
      </div>

      {p.loading ? (
        <div class="card muted">{t('store.loadingIndex')}</div>
      ) : filteredPackages.length === 0 ? (
        <div
          class="card stack"
          role="status"
          aria-live="polite"
          style={{ alignItems: 'center', textAlign: 'center', padding: '28px 20px', gap: '10px' }}
        >
          <strong>{t('store.emptySearchTitle')}</strong>
          <div class="small muted">{t('store.emptySearchDesc')}</div>
          {(p.query.trim() !== '' || p.category !== 'all') && (
            <button
              type="button"
              class="primary"
              onClick={() => {
                p.onQueryChange('');
                p.onCategoryChange('all');
              }}
            >
              {t('store.clearFiltersBtn')}
            </button>
          )}
        </div>
      ) : (
        <div
          style={{
            display: 'grid',
            gridTemplateColumns: 'repeat(auto-fill, minmax(310px, 1fr))',
            gap: '12px',
          }}
        >
          {filteredPackages.map((pkg) => (
            <CatalogPackageCard
              key={pkg.id}
              pkg={pkg}
              locked={p.lockedMap[pkg.id]}
              env={p.env}
              mpvVersion={mpvVersion}
              busy={p.busy}
              onConfigure={p.onConfigure}
              onRequestPlan={p.onRequestPlan}
            />
          ))}
        </div>
      )}
    </div>
  );
}

import { useI18n } from '../../i18n';
import { IconShield } from '../../shared/Icons';
import { handleTabListKeyDown } from '../../shared/types';
import { useUiMode } from '../uiMode';
import type { RecipeSpec } from './StoreRecipesTab';
import type { TapConfig } from './StoreTapsTab';
import * as S from './storeHelpers';

export interface StoreIndexResponse {
  tap: TapConfig;
  taps: TapConfig[];
  index: { serial: number; packages: S.PackageManifest[]; recipes: RecipeSpec[] };
  verifiedKeyId?: string;
  unsigned?: boolean;
  expired: boolean;
  freezeWarning?: string;
  fromCache?: boolean;
  staleCache?: boolean;
  cachedAt?: number;
  previewOnly: boolean;
  securityError?: string;
  stateWarning?: string;
  lockfile: { version: number; packages: Record<string, S.LockedPackage> };
  shaderPresets?: Record<string, string>;
  os: string;
  arch: string;
  mpvVersion?: string;
}

function StoreStatusBadges({
  data,
  isPro,
  onOpenSettings,
}: {
  data: StoreIndexResponse | null;
  isPro: boolean;
  onOpenSettings?: () => void;
}) {
  const { t } = useI18n();
  if (!data) return null;
  const showRow = Boolean(
    data.verifiedKeyId || data.unsigned || (data.previewOnly && !data.securityError) || (isPro && data.os),
  );
  if (!showRow) return null;
  const cacheLabel = data.staleCache
    ? t('store.staleCacheBadge')
    : data.cachedAt
      ? t('store.cacheBadgeAge', { age: S.formatCacheAge(data.cachedAt) })
      : t('store.cacheBadge');

  return (
    <div class="row" style={{ flexWrap: 'wrap' }}>
      {data.verifiedKeyId && (
        <span class="badge ok">
          <IconShield size={12} />
          {isPro ? `Ed25519 (${data.verifiedKeyId} · #${data.index.serial})` : t('store.verifiedSimple')}
        </span>
      )}
      {data.fromCache && <span class={data.staleCache ? 'badge warn' : 'badge'}>{cacheLabel}</span>}
      {!data.fromCache && !data.previewOnly && isPro && <span class="badge">{t('store.liveBadge')}</span>}
      {data.unsigned && <span class="badge warn">{t('store.unsignedBanner')}</span>}
      {data.previewOnly && !data.securityError && (
        <>
          <span class="badge warn">{t('store.previewBanner')}</span>
          {onOpenSettings && (
            <button type="button" class="small" onClick={onOpenSettings}>
              {t('store.openNetSettings')}
            </button>
          )}
        </>
      )}
      {isPro && data.os && (
        <span class="badge">
          {data.os}/{data.arch}
        </span>
      )}
    </div>
  );
}

export function StoreHeaderCard(p: {
  data: StoreIndexResponse | null;
  tapId: string;
  subTab: S.StoreSubTab;
  counts: { packages: number; recipes: number; installed: number; upgradeable: number };
  loading: boolean;
  busy: boolean;
  errMsg: string;
  okMsg: string;
  onSelectTap: (id: string) => void;
  onRefresh: () => void;
  onUpgradeAll: () => void;
  onOpenSettings?: () => void;
  onSelectSubTab: (tab: S.StoreSubTab) => void;
}) {
  const { t } = useI18n();
  const { isPro } = useUiMode();
  const { data, counts } = p;
  const subTabs: Array<{ id: S.StoreSubTab; label: string }> = [
    {
      id: 'catalog',
      label: isPro
        ? t('store.tabCatalog', { count: counts.packages })
        : t('store.simpleTabCatalog', { count: counts.packages }),
    },
    {
      id: 'recipes',
      label: isPro
        ? t('store.tabRecipes', { count: counts.recipes })
        : t('store.simpleTabRecipes', { count: counts.recipes }),
    },
    {
      id: 'installed',
      label: isPro
        ? t('store.tabInstalled', { count: counts.installed })
        : t('store.simpleTabInstalled', { count: counts.installed }),
    },
    ...(isPro
      ? [{ id: 'taps' as const, label: t('store.tabTaps', { count: data?.taps?.length || 1 }) }]
      : []),
  ];
  const tabIds = subTabs.map((item) => item.id);

  return (
    <div class="card stack">
      <div class="row between">
        <div>
          <h2 style={{ margin: '0 0 4px' }}>{isPro ? t('store.title') : t('store.simpleTitle')}</h2>
          <div class="small muted">{isPro ? t('store.proSubtitle') : t('store.simpleSubtitle')}</div>
        </div>
        <div class="row">
          {counts.upgradeable > 0 && (
            <button
              type="button"
              class="primary"
              disabled={p.busy || Boolean(data?.expired)}
              onClick={p.onUpgradeAll}
            >
              {t('store.btnUpgradeAll', { count: counts.upgradeable })}
            </button>
          )}
          {isPro && (
            <select
              aria-label={t('store.tapsHeading')}
              style={{ width: 'auto', minWidth: '170px' }}
              value={p.tapId}
              onChange={(e) => p.onSelectTap((e.target as HTMLSelectElement).value)}
            >
              {(data?.taps || [{ id: 'official', name: 'mpvhub Official Registry' }]).map((tItem) => (
                <option key={tItem.id} value={tItem.id}>
                  {tItem.name}
                </option>
              ))}
            </select>
          )}
          <button type="button" disabled={p.loading || p.busy} onClick={p.onRefresh}>
            {t('common.refresh')}
          </button>
        </div>
      </div>

      <StoreStatusBadges data={data} isPro={isPro} onOpenSettings={p.onOpenSettings} />

      {data?.securityError && (
        <div class="banner err" role="alert">
          {data.securityError}
        </div>
      )}
      {data?.expired && data.freezeWarning && (
        <div class="banner" role="status" aria-live="polite">
          {data.freezeWarning}
        </div>
      )}
      {data?.stateWarning && (
        <div class="banner" role="status" aria-live="polite">
          {data.stateWarning}
        </div>
      )}
      {p.errMsg && (
        <div class="banner err" role="alert">
          {p.errMsg}
        </div>
      )}
      {p.okMsg && (
        <div class="banner ok" role="status" aria-live="polite">
          {p.okMsg}
        </div>
      )}

      <div class="row" style={{ borderTop: '1px solid var(--border)', paddingTop: '12px', flexWrap: 'wrap' }}>
        <div class="seg-group" role="tablist">
          {subTabs.map((item) => (
            <button
              key={item.id}
              type="button"
              role="tab"
              aria-selected={p.subTab === item.id ? 'true' : 'false'}
              class={`seg-btn ${p.subTab === item.id ? 'active' : ''}`}
              onClick={() => p.onSelectSubTab(item.id)}
              onKeyDown={(e) =>
                handleTabListKeyDown(e, tabIds, p.subTab, (id) => p.onSelectSubTab(id as S.StoreSubTab))
              }
            >
              {item.label}
            </button>
          ))}
        </div>
      </div>
    </div>
  );
}

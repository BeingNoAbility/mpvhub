import type { RefObject } from 'preact';
import { isZhLocale, useI18n } from '../../i18n';
import { ToggleSwitch } from '../../shared/Controls';
import { IconBolt, IconRefresh } from '../../shared/Icons';
import { handleTabListKeyDown } from '../../shared/types';
import {
  type DynamicOpt,
  type EnrichedOption,
  formatChoiceLabel,
  GROUPS,
  type OptionCardMeta,
  resolveOptionCardMeta,
} from './mpvConfHelpers';

const TIER_IDS = ['basic', 'standard', 'all'] as const;
const GROUP_IDS = GROUPS.map((g) => g.id);

export interface OptionCardGridProps {
  isPro: boolean;
  isSimple: boolean;
  tier: 'basic' | 'standard' | 'all';
  effectiveTier: 'basic' | 'standard' | 'all';
  group: string;
  query: string;
  modifiedOnly: boolean;
  modifiedCount: number;
  searchRef: RefObject<HTMLInputElement>;
  filteredCatalog: EnrichedOption[];
  allOpts: DynamicOpt[];
  draft: Record<string, string>;
  cleanDraft: Record<string, string>;
  onTierChange: (tier: 'basic' | 'standard' | 'all') => void;
  onGroupChange: (group: string) => void;
  onQueryChange: (query: string) => void;
  onToggleModifiedOnly: () => void;
  onSetOptValue: (opt: EnrichedOption, val: string, removeFromDraft?: boolean) => void;
  onSetDynamicOpt: (name: string, val: string) => void;
}

function OptionSelectControl({
  opt,
  meta,
  locale,
  isZh,
  isSimple,
  onSetOptValue,
}: {
  opt: EnrichedOption;
  meta: OptionCardMeta;
  locale: string;
  isZh: boolean;
  isSimple: boolean;
  onSetOptValue: (opt: EnrichedOption, val: string, removeFromDraft?: boolean) => void;
}) {
  const { t } = useI18n();
  const reasonOf = (c: OptionCardMeta['choices'][number]) =>
    isZh
      ? c.unsupportedReason || c.unsupportedReasonEn || ''
      : c.unsupportedReasonEn || c.unsupportedReason || '';
  const visibleChoices = isSimple
    ? meta.choices.filter((c) => c.supported || c.value === meta.curVal)
    : meta.choices;

  if (meta.useSegSelect) {
    return (
      <fieldset class="seg-group full" aria-label={meta.primaryLabel}>
        {visibleChoices.map((c) => (
          <button
            key={c.value}
            type="button"
            aria-pressed={meta.curVal === c.value ? 'true' : 'false'}
            class={`seg-btn ${meta.curVal === c.value ? 'active' : ''}`}
            disabled={!opt.supportedByMpv || !c.supported}
            title={!c.supported ? reasonOf(c) : c.value}
            onClick={() => onSetOptValue(opt, c.value)}
          >
            {formatChoiceLabel(c, locale, isSimple)}
          </button>
        ))}
      </fieldset>
    );
  }
  return (
    <select
      id={meta.controlInputId}
      value={meta.curVal}
      disabled={!opt.supportedByMpv}
      onChange={(e) => onSetOptValue(opt, (e.target as HTMLSelectElement).value)}
    >
      {meta.curVal === '' && !visibleChoices.some((c) => c.value === '') && (
        <option value="">{t('mpvconf.mpvDefaultOption')}</option>
      )}
      {!visibleChoices.some((c) => c.value === meta.curVal) && meta.curVal && (
        <option value={meta.curVal}>{t('mpvconf.currentVal', { val: meta.curVal })}</option>
      )}
      {visibleChoices.map((c) => (
        <option key={c.value} value={c.value} disabled={!c.supported}>
          {formatChoiceLabel(c, locale, isSimple)}
          {!c.supported ? t('mpvconf.unavailable', { reason: reasonOf(c) }) : ''}
        </option>
      ))}
    </select>
  );
}

function OptionCard({
  opt,
  draft,
  cleanDraft,
  locale,
  isZh,
  isPro,
  isSimple,
  onSetOptValue,
}: {
  opt: EnrichedOption;
  draft: Record<string, string>;
  cleanDraft: Record<string, string>;
  locale: string;
  isZh: boolean;
  isPro: boolean;
  isSimple: boolean;
  onSetOptValue: (opt: EnrichedOption, val: string, removeFromDraft?: boolean) => void;
}) {
  const { t } = useI18n();
  const meta = resolveOptionCardMeta(opt, draft, cleanDraft, locale, isPro, isSimple, t);

  return (
    <div
      class="card stack"
      style={{
        gap: '10px',
        justifyContent: 'space-between',
        ...(meta.postAnchorDiffers ? { borderColor: 'var(--warn)' } : {}),
      }}
    >
      <div class="stack" style={{ gap: '6px' }}>
        <div class="row between" style={{ flexWrap: 'nowrap', alignItems: 'flex-start', gap: '8px' }}>
          <div style={{ minWidth: 0, flex: 1 }}>
            {meta.hasDirectInput ? (
              <label htmlFor={meta.controlInputId} style={{ display: 'block', fontWeight: 700 }}>
                {meta.primaryLabel}
              </label>
            ) : (
              <strong style={{ display: 'block' }}>{meta.primaryLabel}</strong>
            )}
            {isPro && (
              <div
                class="small muted"
                style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
              >
                <code>{opt.key}</code>
              </div>
            )}
          </div>
          <div class="row" style={{ gap: '4px', flexWrap: 'nowrap', flexShrink: 0 }}>
            {(isPro || meta.hasDraft || meta.isPluginEffective || meta.hasUserVal) && (
              <span class={meta.sourceClass}>{meta.sourceLabel}</span>
            )}
            {isPro && (
              <span class="badge" title={opt.livePreview ? t('mpvconf.tipLive') : t('mpvconf.tipRestart')}>
                {opt.livePreview ? <IconBolt size={11} /> : <IconRefresh size={11} />}
              </span>
            )}
            {meta.hasDraft && (
              <button
                type="button"
                class="ghost"
                title={t('mpvconf.tipUnmanage')}
                aria-label={`${t('mpvconf.tipUnmanage')}: ${meta.primaryLabel}`}
                style={{ padding: '2px 6px', lineHeight: 1 }}
                onClick={() => onSetOptValue(opt, '', true)}
              >
                ×
              </button>
            )}
          </div>
        </div>
        {meta.desc && <div class="small muted">{meta.desc}</div>}
        {!opt.supportedByMpv && (
          <div>
            <span class="badge warn">{t('mpvconf.unsupportedByMpv')}</span>
          </div>
        )}
        {meta.postAnchorDiffers && (
          <div class="small" style={{ color: 'var(--warn-text)' }}>
            {t('mpvconf.postAnchorWarn', { loc: meta.userLoc, val: opt.userValue || '' })}
          </div>
        )}
      </div>

      <div>
        {opt.control === 'bool' && (
          <ToggleSwitch
            checked={meta.curVal === 'yes' || meta.curVal === 'true'}
            disabled={!opt.supportedByMpv}
            labelOn={t('common.enabled')}
            labelOff={t('common.disabled')}
            ariaLabel={meta.primaryLabel}
            onChange={(on) => onSetOptValue(opt, on ? 'yes' : 'no')}
          />
        )}
        {opt.control === 'select' && (
          <OptionSelectControl
            opt={opt}
            meta={meta}
            locale={locale}
            isZh={isZh}
            isSimple={isSimple}
            onSetOptValue={onSetOptValue}
          />
        )}
        {opt.control === 'number' && (
          <div class="row">
            <input
              id={meta.controlInputId}
              type="range"
              disabled={!opt.supportedByMpv}
              min={opt.min ?? 0}
              max={opt.max ?? 100}
              step={opt.step ?? 1}
              value={meta.sliderVal}
              onInput={(e) => onSetOptValue(opt, (e.target as HTMLInputElement).value)}
              style={{ flex: 1 }}
            />
            <span class="badge">{meta.curVal}</span>
          </div>
        )}
        {opt.control === 'string' && (
          <input
            id={meta.controlInputId}
            type="text"
            disabled={!opt.supportedByMpv}
            value={meta.curVal}
            onInput={(e) => onSetOptValue(opt, (e.target as HTMLInputElement).value)}
            onBlur={() => {
              const draftVal = draft[opt.key];
              if (draftVal !== undefined && draftVal.trim() === '') onSetOptValue(opt, '', true);
            }}
          />
        )}
      </div>
    </div>
  );
}

export function OptionCardGrid({
  isPro,
  isSimple,
  tier,
  effectiveTier,
  group,
  query,
  modifiedOnly,
  modifiedCount,
  searchRef,
  filteredCatalog,
  allOpts,
  draft,
  cleanDraft,
  onTierChange,
  onGroupChange,
  onQueryChange,
  onToggleModifiedOnly,
  onSetOptValue,
  onSetDynamicOpt,
}: OptionCardGridProps) {
  const { t, locale } = useI18n();
  const isZh = isZhLocale(locale);
  const visibleCatalog = isSimple ? filteredCatalog.filter((opt) => opt.supportedByMpv) : filteredCatalog;

  const renderGroupTabs = () => (
    <div class="row" role="tablist" style={{ gap: '6px' }}>
      {GROUPS.map((g) => (
        <button
          key={g.id}
          type="button"
          role="tab"
          aria-selected={group === g.id ? 'true' : 'false'}
          class={group === g.id ? 'primary' : 'ghost'}
          style={{ padding: '5px 10px', fontSize: '12.5px' }}
          onClick={() => onGroupChange(g.id)}
          onKeyDown={(e) => handleTabListKeyDown(e, GROUP_IDS, group, onGroupChange)}
        >
          {t(g.labelKey)}
        </button>
      ))}
    </div>
  );

  return (
    <>
      <div class="card stack" style={{ gap: '10px', padding: '14px 16px' }}>
        <div class="row between" style={{ gap: '10px' }}>
          {isPro ? (
            <div class="row" style={{ gap: '8px' }}>
              <div class="seg-group" role="tablist">
                {TIER_IDS.map((id) => {
                  const labelKey =
                    id === 'basic'
                      ? 'mpvconf.tierBasic'
                      : id === 'standard'
                        ? 'mpvconf.tierStandard'
                        : 'mpvconf.tierAll';
                  return (
                    <button
                      key={id}
                      type="button"
                      role="tab"
                      aria-selected={tier === id ? 'true' : 'false'}
                      class={`seg-btn ${tier === id ? 'active' : ''}`}
                      onClick={() => onTierChange(id)}
                      onKeyDown={(e) =>
                        handleTabListKeyDown(e, TIER_IDS, tier, (next) =>
                          onTierChange(next as 'basic' | 'standard' | 'all'),
                        )
                      }
                    >
                      {t(labelKey)}
                    </button>
                  );
                })}
              </div>
              {tier !== 'all' && (
                <button
                  type="button"
                  aria-pressed={modifiedOnly ? 'true' : 'false'}
                  class={modifiedOnly ? 'primary' : 'ghost small'}
                  onClick={onToggleModifiedOnly}
                >
                  {t('mpvconf.modifiedOnly', { count: modifiedCount })}
                </button>
              )}
            </div>
          ) : (
            renderGroupTabs()
          )}
          <div
            style={{
              minWidth: isPro ? '240px' : '200px',
              flex: isPro ? '0 1 320px' : '1 1 200px',
              maxWidth: isPro ? '320px' : '260px',
            }}
          >
            <input
              ref={searchRef}
              type="search"
              aria-label={isPro ? t('mpvconf.searchPlaceholder') : t('mpvconf.simpleSearchPlaceholder')}
              placeholder={isPro ? t('mpvconf.searchPlaceholder') : t('mpvconf.simpleSearchPlaceholder')}
              value={query}
              onInput={(e) => onQueryChange((e.target as HTMLInputElement).value)}
            />
          </div>
        </div>
        {isPro && effectiveTier !== 'all' && renderGroupTabs()}
      </div>

      {effectiveTier !== 'all' ? (
        <div
          style={{
            display: 'grid',
            gridTemplateColumns: 'repeat(auto-fill, minmax(310px, 1fr))',
            gap: '12px',
          }}
        >
          {visibleCatalog.map((opt) => (
            <OptionCard
              key={opt.key}
              opt={opt}
              draft={draft}
              cleanDraft={cleanDraft}
              locale={locale}
              isZh={isZh}
              isPro={isPro}
              isSimple={isSimple}
              onSetOptValue={onSetOptValue}
            />
          ))}
        </div>
      ) : (
        <div class="card stack">
          <div class="small muted">{t('mpvconf.allHint')}</div>
          {allOpts.map((o) => (
            <div
              key={o.name}
              class="row between small"
              style={{ borderBottom: '1px solid var(--border)', paddingBottom: '8px' }}
            >
              <div>
                <label htmlFor={`mpvall-${o.name}`}>
                  <code>--{o.name}</code>
                </label>{' '}
                {o.deprecated && <span class="badge warn">{t('mpvconf.deprecated')}</span>}
                <div class="muted">{o.rawSpec}</div>
              </div>
              <div class="row" style={{ minWidth: '220px' }}>
                <input
                  id={`mpvall-${o.name}`}
                  type="text"
                  placeholder={o.default || t('mpvconf.enterValPlaceholder')}
                  value={draft[o.name] || ''}
                  onInput={(e) => onSetDynamicOpt(o.name, (e.target as HTMLInputElement).value)}
                />
              </div>
            </div>
          ))}
        </div>
      )}
    </>
  );
}

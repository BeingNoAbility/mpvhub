import { isZhLocale, useI18n } from '../../i18n';

export interface LanguagePreset {
  id: string;
  labelEn: string;
  labelZh: string;
  descEn: string;
  descZh: string;
  alang: string;
  slang: string;
}

export const FALLBACK_LANGUAGE_PRESETS: readonly LanguagePreset[] = [
  {
    id: 'anime-zh-hans',
    labelEn: 'Anime: JP Audio + Simplified Chinese Subs',
    labelZh: '追番：日语原声 + 简中字幕',
    descEn:
      'Prefer Japanese audio with Simplified Chinese (BCP-47 + fansub tags) subtitles, falling back to Traditional Chinese and English.',
    descZh: '优先选择日语原声音轨与简体中文字幕（优先匹配 BCP-47 与字幕组简中标签），次选繁中与英语。',
    alang: 'jpn,ja,zh-Hans,zh-CN,zh,chi,zho,en',
    slang: 'zh-Hans,zh-CN,chs,sc,zh,chi,zho,zh-Hant,cht,tc,en',
  },
  {
    id: 'anime-zh-hant',
    labelEn: 'Anime: JP Audio + Traditional Chinese Subs',
    labelZh: '追番：日语原声 + 繁中字幕',
    descEn:
      'Prefer Japanese audio with Traditional Chinese (BCP-47 + fansub tags) subtitles, falling back to Simplified Chinese and English.',
    descZh: '优先选择日语原声音轨与繁体中文字幕（优先匹配 BCP-47 与字幕组繁中标签），次选简中与英语。',
    alang: 'jpn,ja,zh-Hant,zh-TW,zh-HK,zh,chi,zho,en',
    slang: 'zh-Hant,zh-TW,zh-HK,cht,tc,zh,chi,zho,zh-Hans,chs,sc,en',
  },
  {
    id: 'anime-en',
    labelEn: 'Anime: JP Audio + English Subs',
    labelZh: '追番：日语原声 + 英文字幕',
    descEn: 'Prefer Japanese audio with English subtitles.',
    descZh: '优先选择日语原声音轨与英文字幕。',
    alang: 'jpn,ja,en,eng',
    slang: 'en,eng,en-US,en-GB',
  },
  {
    id: 'zh-hans',
    labelEn: 'Simplified Chinese Priority',
    labelZh: '简体中文优先',
    descEn: 'Prefer Simplified Chinese for both audio and subtitles, falling back to English.',
    descZh: '音轨与字幕均优先选择简体中文，其次回退英语。',
    alang: 'zh-Hans,zh-CN,zh,chi,zho,cmn,en',
    slang: 'zh-Hans,zh-CN,chs,sc,zh,chi,zho,en',
  },
  {
    id: 'zh-hant',
    labelEn: 'Traditional Chinese Priority',
    labelZh: '繁体中文优先',
    descEn: 'Prefer Traditional Chinese for both audio and subtitles, falling back to English.',
    descZh: '音轨与字幕均优先选择繁体中文，其次回退英语。',
    alang: 'zh-Hant,zh-TW,zh-HK,zh,chi,zho,en',
    slang: 'zh-Hant,zh-TW,zh-HK,cht,tc,zh,chi,zho,en',
  },
  {
    id: 'en-priority',
    labelEn: 'English Priority',
    labelZh: '英语优先',
    descEn: 'Prefer English for both audio and subtitles.',
    descZh: '音轨与字幕均优先选择英语。',
    alang: 'en,eng,en-US,en-GB',
    slang: 'en,eng,en-US,en-GB',
  },
];

export function formatWrappableLangList(raw: string): string {
  return raw.replace(/,/g, ',\u200B');
}

export function normalizeLangList(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  return trimmed
    .split(',')
    .map((s) => s.trim())
    .join(',');
}

export function matchLanguagePreset(
  presets: readonly LanguagePreset[],
  alang: string,
  slang: string,
): { activePresetId: string | null; isDefault: boolean; isCustom: boolean } {
  const normA = normalizeLangList(alang);
  const normS = normalizeLangList(slang);
  if (normA === '' && normS === '') {
    return { activePresetId: null, isDefault: true, isCustom: false };
  }
  const found = presets.find(
    (p) => normalizeLangList(p.alang) === normA && normalizeLangList(p.slang) === normS,
  );
  if (found) {
    return { activePresetId: found.id, isDefault: false, isCustom: false };
  }
  return { activePresetId: null, isDefault: false, isCustom: true };
}

export interface LanguagePresetCardProps {
  presets?: readonly LanguagePreset[];
  alang: string;
  slang: string;
  isPro: boolean;
  busy?: boolean;
  canReset?: boolean;
  onSelectPreset: (alang: string, slang: string) => void;
  onResetDefault: () => void;
}

export function LanguagePresetCard({
  presets,
  alang,
  slang,
  isPro,
  busy = false,
  canReset,
  onSelectPreset,
  onResetDefault,
}: LanguagePresetCardProps) {
  const { t, locale } = useI18n();
  const isZh = isZhLocale(locale);
  const list = presets && presets.length > 0 ? presets : FALLBACK_LANGUAGE_PRESETS;
  const { activePresetId, isDefault, isCustom } = matchLanguagePreset(list, alang, slang);
  const activePreset = activePresetId ? list.find((p) => p.id === activePresetId) : null;
  const resetEnabled = canReset ?? !isDefault;

  return (
    <section class="card stack" aria-labelledby="mpvconf-lang-presets-title" style={{ gap: '12px' }}>
      <div class="row between" style={{ gap: '10px', flexWrap: 'wrap' }}>
        <div class="stack" style={{ gap: '3px' }}>
          <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
            <h3 id="mpvconf-lang-presets-title" style={{ margin: 0 }}>
              {t('mpvconf.langPresetsTitle')}
            </h3>
            {activePreset && (
              <span class="badge ok">{isZh ? activePreset.labelZh : activePreset.labelEn}</span>
            )}
            {isDefault && <span class="badge">{t('mpvconf.langBadgeDefault')}</span>}
            {isCustom && <span class="badge accent">{t('mpvconf.langBadgeCustom')}</span>}
          </div>
          <div class="small muted">{t('mpvconf.langHonestNote')}</div>
        </div>
        <button type="button" class="ghost small" disabled={busy || !resetEnabled} onClick={onResetDefault}>
          {t('mpvconf.langResetBtn')}
        </button>
      </div>

      <div class="lang-preset-grid">
        {list.map((p) => {
          const selected = activePresetId === p.id;
          return (
            <button
              key={p.id}
              type="button"
              data-preset-id={p.id}
              aria-pressed={selected ? 'true' : 'false'}
              class={`scenario-card ${selected ? 'selected' : ''}`}
              disabled={busy}
              onClick={() => onSelectPreset(p.alang, p.slang)}
            >
              <strong>{isZh ? p.labelZh : p.labelEn}</strong>
              <span class="small muted">{isZh ? p.descZh : p.descEn}</span>
              {isPro && (
                <div class="stack small muted" style={{ gap: '2px', marginTop: '4px', width: '100%' }}>
                  <code style={{ overflowWrap: 'anywhere' }}>
                    {t('mpvconf.langAlangShort', { val: formatWrappableLangList(p.alang) })}
                  </code>
                  <code style={{ overflowWrap: 'anywhere' }}>
                    {t('mpvconf.langSlangShort', { val: formatWrappableLangList(p.slang) })}
                  </code>
                </div>
              )}
            </button>
          );
        })}
      </div>

      {isCustom && (
        <div class="card inset small muted" style={{ padding: '8px 12px' }}>
          {t('mpvconf.langCustomSummary', {
            alang: alang.trim() || t('mpvconf.langEmptyTag'),
            slang: slang.trim() || t('mpvconf.langEmptyTag'),
          })}
        </div>
      )}
    </section>
  );
}

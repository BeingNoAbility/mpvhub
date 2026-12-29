import { useEffect, useRef, useState } from 'preact/hooks';
import { pickLocalizedField, pickOptionChoiceLabel, useI18n } from '../i18n';
import { ToggleSwitch } from './Controls';
import {
  eventToMpvKey,
  formatMpvKeyDisplay,
  normalizeKeyToken,
  normalizeOptionChoice,
  shouldShowKeyDisplayHint,
  type FieldGroupSpec,
  type SecretFieldState,
  type UnifiedFieldSpec,
} from './types';

let formRendererSeq = 0;

function normalizeColorHex(v: string): string {
  const s = v.trim();
  if (/^#[0-9a-fA-F]{6}$/.test(s)) return s;
  if (/^#[0-9a-fA-F]{8}$/.test(s)) return s.slice(0, 7);
  return '#ffffff';
}

export interface FormRendererProps {
  fields: UnifiedFieldSpec[];
  groups?: FieldGroupSpec[];
  values: Record<string, unknown>;
  valueMode: 'typed' | 'string';
  layout?: 'grid' | 'rows';
  isPro?: boolean;
  secretStates?: Record<string, SecretFieldState>;
  clearSecrets?: Record<string, boolean>;
  fieldErrors?: Record<string, string>;
  occupiedKeys?: Record<string, Array<{ source: string; owner: string; command?: string }>>;
  resetKey?: number;
  onChange: (field: UnifiedFieldSpec, nextVal: unknown) => void;
  onToggleClearSecret?: (key: string, nextClear: boolean) => void;
}

export function FormRenderer({
  fields,
  groups = [],
  values,
  valueMode,
  layout = 'grid',
  isPro = false,
  secretStates,
  clearSecrets = {},
  fieldErrors = {},
  occupiedKeys,
  resetKey,
  onChange,
  onToggleClearSecret,
}: FormRendererProps) {
  const { locale, t } = useI18n();
  const idPrefixRef = useRef(`fr${++formRendererSeq}`);
  const [recordingKey, setRecordingKey] = useState<string | null>(null);
  const [tagsText, setTagsText] = useState<Record<string, string>>({});

  // Keep raw textarea text synced for typed tags fields
  useEffect(() => {
    const next: Record<string, string> = {};
    for (const f of fields) {
      if (f.type === 'tags') {
        const cur = values[f.key];
        next[f.key] = Array.isArray(cur)
          ? (cur as string[]).join('\n')
          : typeof cur === 'string'
            ? cur
            : '';
      }
    }
    setTagsText(next);
  }, [fields, resetKey]);

  useEffect(() => {
    if (!recordingKey) return;
    const targetField = fields.find((f) => f.key === recordingKey);
    if (!targetField) {
      setRecordingKey(null);
      return;
    }
    const onKeyDown = (ev: KeyboardEvent) => {
      ev.preventDefault();
      ev.stopPropagation();
      const mapped = eventToMpvKey(ev);
      if (!mapped) return;
      if (mapped === '__CANCEL__') {
        setRecordingKey(null);
        return;
      }
      onChange(targetField, mapped);
      setRecordingKey(null);
    };
    const onBlur = () => setRecordingKey(null);
    window.addEventListener('keydown', onKeyDown, true);
    window.addEventListener('blur', onBlur);
    return () => {
      window.removeEventListener('keydown', onKeyDown, true);
      window.removeEventListener('blur', onBlur);
    };
  }, [recordingKey, fields, onChange]);

  const groupIds = new Set(groups.map((g) => g.id));
  const ungrouped: UnifiedFieldSpec[] = [];
  const byGroup: Record<string, UnifiedFieldSpec[]> = {};
  for (const g of groups) byGroup[g.id] = [];

  for (const f of fields) {
    if (f.group && groupIds.has(f.group)) {
      byGroup[f.group].push(f);
    } else {
      ungrouped.push(f);
    }
  }

  const makeInputId = (key: string) => `${idPrefixRef.current}-${key.replace(/[^a-zA-Z0-9_-]/g, '_')}`;

  const isSegmentedSelect = (f: UnifiedFieldSpec): boolean => {
    if (f.type !== 'select') return false;
    const normOpts = (f.options || []).map(normalizeOptionChoice);
    const val = values[f.key];
    const strVal = val === undefined || val === null ? '' : String(val);
    return layout === 'rows'
      && normOpts.length >= 2
      && normOpts.length <= 3
      && (!strVal || normOpts.some((o) => String(o.value) === strVal))
      && normOpts.every((o) => pickOptionChoiceLabel(o, locale).length <= 16);
  };

  const hasLabelledControlId = (f: UnifiedFieldSpec): boolean => {
    if (f.type === 'bool') return false;
    if (f.type === 'keybinding' && !isPro) return false;
    if (isSegmentedSelect(f)) return false;
    return true;
  };

  const renderControl = (f: UnifiedFieldSpec, labelText: string, inputId: string, placeholderText?: string) => {
    const val = values[f.key];
    const strVal = val === undefined || val === null ? '' : String(val);
    const secState = f.secretState || secretStates?.[f.key];
    const isClearing = Boolean(clearSecrets[f.key]);
    const normOpts = (f.options || []).map(normalizeOptionChoice);

    if (f.type === 'bool') {
      const checked = valueMode === 'string'
        ? (strVal === 'yes' || strVal === 'true')
        : Boolean(val);
      return (
        <div>
          <ToggleSwitch
            checked={checked}
            disabled={Boolean(f.readonly)}
            labelOn={t('common.enabled')}
            labelOff={t('common.disabled')}
            ariaLabel={labelText}
            onChange={(next) => onChange(f, valueMode === 'string' ? (next ? 'yes' : 'no') : next)}
          />
        </div>
      );
    }

    if (f.type === 'range') {
      const numVal = Number(val ?? f.default ?? f.min ?? 0);
      return (
        <div class="row" style={{ gap: '8px' }}>
          <input
            id={inputId}
            type="range"
            disabled={Boolean(f.readonly)}
            min={f.min ?? 0}
            max={f.max ?? 100}
            step={f.step ?? 1}
            value={Number.isFinite(numVal) ? numVal : (f.min ?? 0)}
            onInput={(e) => {
              const raw = (e.target as HTMLInputElement).value;
              onChange(f, valueMode === 'string' ? raw : Number(raw));
            }}
          />
          <span class="badge">{strVal || String(numVal)}{f.unit || ''}</span>
        </div>
      );
    }

    if (f.type === 'number') {
      return (
        <input
          id={inputId}
          type="number"
          disabled={Boolean(f.readonly)}
          min={f.min}
          max={f.max}
          step={f.step ?? 'any'}
          placeholder={placeholderText}
          value={strVal}
          onInput={(e) => {
            const raw = (e.target as HTMLInputElement).value;
            onChange(f, valueMode === 'string' ? raw : (raw === '' ? null : Number(raw)));
          }}
        />
      );
    }

    if (f.type === 'string') {
      return (
        <input
          id={inputId}
          type="text"
          readOnly={Boolean(f.readonly)}
          placeholder={placeholderText}
          value={strVal}
          onInput={(e) => onChange(f, (e.target as HTMLInputElement).value)}
        />
      );
    }

    if (f.type === 'secret') {
      return (
        <div class="stack" style={{ gap: '6px' }}>
          <input
            id={inputId}
            type="password"
            autoComplete="new-password"
            disabled={Boolean(f.readonly) || isClearing}
            placeholder={
              isClearing
                ? t('ext.secretClearPlaceholder')
                : secState?.configured
                  ? t('ext.secretKeepPlaceholder')
                  : (placeholderText || t('ext.secretNewPlaceholder'))
            }
            value={strVal}
            onInput={(e) => {
              const next = (e.target as HTMLInputElement).value;
              onChange(f, next);
              if (isClearing && next.trim() !== '' && onToggleClearSecret) {
                onToggleClearSecret(f.key, false);
              }
            }}
          />
          {secState?.configured && secState.source !== 'env' && !f.readonly && onToggleClearSecret && (
            <div class="row">
              <button
                type="button"
                class={isClearing ? 'primary' : 'danger'}
                onClick={() => onToggleClearSecret(f.key, !isClearing)}
              >
                {isClearing ? t('ext.secretCancelClear') : t('ext.secretClearBtn')}
              </button>
            </div>
          )}
        </div>
      );
    }

    if (f.type === 'color') {
      return (
        <div class="row" style={{ gap: '8px' }}>
          <input
            type="color"
            aria-label={labelText}
            disabled={Boolean(f.readonly)}
            style={{ width: '44px', padding: '2px', height: '34px' }}
            value={normalizeColorHex(strVal || String(f.default ?? '#ffffff'))}
            onInput={(e) => onChange(f, (e.target as HTMLInputElement).value)}
          />
          <input
            id={inputId}
            type="text"
            readOnly={Boolean(f.readonly)}
            placeholder={placeholderText || '#RRGGBB'}
            value={strVal}
            onInput={(e) => onChange(f, (e.target as HTMLInputElement).value)}
          />
        </div>
      );
    }

    if (f.type === 'select' && normOpts.length > 0) {
      if (isSegmentedSelect(f)) {
        return (
          <div class="seg-group full" role="group" aria-label={labelText}>
            {normOpts.map((opt) => (
              <button
                key={String(opt.value)}
                type="button"
                aria-pressed={strVal === String(opt.value) ? 'true' : 'false'}
                disabled={Boolean(f.readonly)}
                class={`seg-btn ${strVal === String(opt.value) ? 'active' : ''}`}
                style={{ flex: 1, padding: '5px 8px', fontSize: '12.5px' }}
                onClick={() => onChange(f, valueMode === 'string' ? String(opt.value) : opt.value)}
              >
                {pickOptionChoiceLabel(opt, locale)}
              </button>
            ))}
          </div>
        );
      }
      return (
        <select
          id={inputId}
          disabled={Boolean(f.readonly)}
          value={strVal}
          onChange={(e) => {
            const raw = (e.target as HTMLSelectElement).value;
            if (valueMode === 'string') {
              onChange(f, raw);
              return;
            }
            const matched = normOpts.find((opt) => String(opt.value) === raw);
            onChange(f, matched ? matched.value : raw);
          }}
        >
          {strVal && !normOpts.some((o) => String(o.value) === strVal) && (
            <option value={strVal}>{t('store.optDiskVal', { val: strVal })}</option>
          )}
          {normOpts.map((opt) => (
            <option key={String(opt.value)} value={String(opt.value)}>
              {pickOptionChoiceLabel(opt, locale)}
            </option>
          ))}
        </select>
      );
    }

    if (f.type === 'tags') {
      const curText = tagsText[f.key] ?? (Array.isArray(val) ? (val as string[]).join('\n') : strVal);
      return (
        <textarea
          id={inputId}
          rows={3}
          readOnly={Boolean(f.readonly)}
          placeholder={placeholderText}
          value={curText}
          onInput={(e) => {
            const raw = (e.target as HTMLTextAreaElement).value;
            setTagsText((prev) => ({ ...prev, [f.key]: raw }));
            if (valueMode === 'string') {
              onChange(f, raw.split(/[\n,]/).map((s) => s.trim()).filter(Boolean).join(','));
            } else {
              onChange(f, raw.split(/[\n,]/).map((s) => s.trim()).filter(Boolean));
            }
          }}
        />
      );
    }

    if (f.type === 'keybinding') {
      const isRec = recordingKey === f.key;
      const nk = normalizeKeyToken(strVal);
      const displayKey = formatMpvKeyDisplay(strVal);
      const hits = nk && occupiedKeys ? (occupiedKeys[nk] || []) : [];
      return (
        <div class="stack" style={{ gap: '5px' }}>
          <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
            {isPro ? (
              <>
                <input
                  id={inputId}
                  type="text"
                  readOnly={Boolean(f.readonly)}
                  style={{ width: '120px', fontFamily: 'monospace', fontSize: '12.5px' }}
                  placeholder={placeholderText || 'Ctrl+k'}
                  value={strVal}
                  onInput={(e) => onChange(f, (e.target as HTMLInputElement).value)}
                />
                {shouldShowKeyDisplayHint(strVal) && (
                  <span class="badge small" style={{ fontFamily: 'monospace' }}>{displayKey}</span>
                )}
              </>
            ) : (
              <code class="badge" style={{ fontFamily: 'monospace', fontSize: '12.5px', padding: '5px 10px' }}>
                {displayKey || '—'}
              </code>
            )}
            {!f.readonly && (
              <>
                <button
                  type="button"
                  class={isRec ? 'primary' : ''}
                  onClick={() => setRecordingKey(isRec ? null : f.key)}
                >
                  {isRec ? t('store.kbRecording') : t('store.kbRecord')}
                </button>
                {strVal && (
                  <button type="button" onClick={() => onChange(f, '')}>
                    {t('store.kbDisable')}
                  </button>
                )}
              </>
            )}
          </div>
          {hits.length > 0 && (
            <div class="banner err small" role="alert" style={{ padding: '4px 8px' }}>
              {hits.map((c, idx) => (
                <div key={idx}>
                  {c.source === 'user-input-conf'
                    ? t('store.kbConflictUser', { cmd: c.command || '' })
                    : t('store.kbConflictPlugin', { owner: c.owner })}
                </div>
              ))}
            </div>
          )}
        </div>
      );
    }

    return (
      <div class="stack" style={{ gap: '4px' }}>
        <input id={inputId} type="text" readOnly value={typeof val === 'object' ? JSON.stringify(val) : strVal} />
        <span class="small muted">{t('ext.unknownControl', { type: f.type })}</span>
      </div>
    );
  };

  const renderFieldList = (list: UnifiedFieldSpec[]) => {
    if (layout === 'rows') {
      return (
        <div class="stack">
          {list.map((f) => {
            const inputId = makeInputId(f.key);
            const labelText = pickLocalizedField(f.label, f.l10n, 'label', locale);
            const descText = f.description ? pickLocalizedField(f.description, f.l10n, 'description', locale) : undefined;
            const phText = f.placeholder ? pickLocalizedField(f.placeholder, f.l10n, 'placeholder', locale) : undefined;
            const secState = f.secretState || secretStates?.[f.key];
            const isClearing = Boolean(clearSecrets[f.key]);
            const ferr = fieldErrors[f.key];
            const unitSuffix = f.unit && f.type !== 'range' ? ` (${f.unit})` : '';
            return (
              <div key={f.key} class="row between" style={{ padding: '8px 0', borderBottom: '1px solid var(--border)', gap: '12px' }}>
                <div style={{ flex: '1 1 260px' }}>
                  <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
                    {hasLabelledControlId(f) ? (
                      <label htmlFor={inputId}><strong>{labelText}{unitSuffix}</strong></label>
                    ) : (
                      <strong>{labelText}{unitSuffix}</strong>
                    )}
                    {isPro && <code class="small muted">{f.key}</code>}
                    {isPro && f.source && <span class="badge">{f.source}</span>}
                    {f.type === 'secret' && (
                      <span class={secState?.configured ? 'badge ok' : 'badge'}>
                        {isClearing
                          ? t('ext.secretClearing')
                          : secState?.configured
                            ? `${secState.source === 'env' ? t('ext.secretEnv') : t('ext.secretSet')}${secState.maskedHint ? ` ${secState.maskedHint}` : ''}`
                            : t('ext.secretUnset')}
                      </span>
                    )}
                  </div>
                  {descText && <div class="small muted">{descText}</div>}
                  {ferr && <div class="small" role="alert" style={{ color: 'var(--err-text)' }}>{ferr}</div>}
                </div>
                <div style={{ width: '270px', maxWidth: '100%' }}>
                  {renderControl(f, labelText, inputId, phText)}
                </div>
              </div>
            );
          })}
        </div>
      );
    }

    return (
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(270px, 1fr))', gap: '14px' }}>
        {list.map((f) => {
          const inputId = makeInputId(f.key);
          const labelText = pickLocalizedField(f.label, f.l10n, 'label', locale);
          const descText = f.description ? pickLocalizedField(f.description, f.l10n, 'description', locale) : undefined;
          const phText = f.placeholder ? pickLocalizedField(f.placeholder, f.l10n, 'placeholder', locale) : undefined;
          const secState = f.secretState || secretStates?.[f.key];
          const isClearing = Boolean(clearSecrets[f.key]);
          const ferr = fieldErrors[f.key];
          const unitSuffix = f.unit && f.type !== 'range' ? ` (${f.unit})` : '';
          return (
            <div key={f.key} class="stack" style={{ gap: '6px' }}>
              <div class="row between">
                {hasLabelledControlId(f) ? (
                  <label class="small" htmlFor={inputId}>
                    {labelText}{unitSuffix}
                  </label>
                ) : (
                  <span class="small">
                    {labelText}{unitSuffix}
                  </span>
                )}
                {f.type === 'secret' && (
                  <span class={secState?.configured ? 'badge ok' : 'badge'}>
                    {isClearing
                      ? t('ext.secretClearing')
                      : secState?.configured
                        ? `${secState.source === 'env' ? t('ext.secretEnv') : t('ext.secretSet')}${secState.maskedHint ? ` ${secState.maskedHint}` : ''}`
                        : t('ext.secretUnset')}
                  </span>
                )}
              </div>
              {renderControl(f, labelText, inputId, phText)}
              {descText && <div class="small muted">{descText}</div>}
              {ferr && <div class="small" role="alert" style={{ color: 'var(--err-text)' }}>{ferr}</div>}
            </div>
          );
        })}
      </div>
    );
  };

  return (
    <div class="stack">
      {ungrouped.length > 0 && (
        layout === 'grid'
          ? <div class="card stack">{renderFieldList(ungrouped)}</div>
          : renderFieldList(ungrouped)
      )}
      {groups.map((grp) => {
        const grpFields = byGroup[grp.id] || [];
        if (grpFields.length === 0) return null;
        const grpLabel = pickLocalizedField(grp.label, grp.l10n, 'label', locale);
        const grpDesc = grp.description ? pickLocalizedField(grp.description, grp.l10n, 'description', locale) : undefined;
        if (grp.collapsible) {
          return (
            <details key={grp.id} class={layout === 'grid' ? 'card stack' : 'disclosure'} open={false}>
              <summary style={{ cursor: 'pointer', fontWeight: 600, fontSize: '14.5px' }}>
                {grpLabel}
                {grpDesc && <span class="small muted" style={{ fontWeight: 400, marginLeft: '8px' }}>{grpDesc}</span>}
              </summary>
              <div style={{ marginTop: '12px' }}>{renderFieldList(grpFields)}</div>
            </details>
          );
        }
        return (
          <div key={grp.id} class={layout === 'grid' ? 'card stack' : 'stack'} style={layout === 'rows' ? { marginTop: '10px' } : undefined}>
            <div>
              <h3 style={{ margin: 0, fontSize: '15px' }}>{grpLabel}</h3>
              {grpDesc && <div class="small muted">{grpDesc}</div>}
            </div>
            {renderFieldList(grpFields)}
          </div>
        );
      })}
    </div>
  );
}

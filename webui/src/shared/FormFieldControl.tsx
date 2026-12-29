import { pickOptionChoiceLabel, useI18n } from '../i18n';
import { ToggleSwitch } from './Controls';
import {
  formatMpvKeyDisplay,
  normalizeKeyToken,
  normalizeOptionChoice,
  type SecretFieldState,
  shouldShowKeyDisplayHint,
  type UnifiedFieldSpec,
} from './types';

function normalizeColorHex(v: string): string {
  const s = v.trim();
  if (/^#[0-9a-fA-F]{6}$/.test(s)) return s;
  if (/^#[0-9a-fA-F]{8}$/.test(s)) return s.slice(0, 7);
  return '#ffffff';
}

export function isSegmentedSelect(
  f: UnifiedFieldSpec,
  value: unknown,
  layout: 'grid' | 'rows',
  locale: string,
): boolean {
  if (f.type !== 'select') return false;
  const normOpts = (f.options || []).map(normalizeOptionChoice);
  const strVal = value === undefined || value === null ? '' : String(value);
  return (
    layout === 'rows' &&
    normOpts.length >= 2 &&
    normOpts.length <= 3 &&
    (!strVal || normOpts.some((o) => String(o.value) === strVal)) &&
    normOpts.every((o) => pickOptionChoiceLabel(o, locale).length <= 16)
  );
}

export function hasLabelledControlId(
  f: UnifiedFieldSpec,
  value: unknown,
  layout: 'grid' | 'rows',
  locale: string,
  isPro: boolean,
): boolean {
  if (f.type === 'bool') return false;
  if (f.type === 'keybinding' && !isPro) return false;
  if (isSegmentedSelect(f, value, layout, locale)) return false;
  return true;
}

export interface FormFieldControlProps {
  field: UnifiedFieldSpec;
  labelText: string;
  inputId: string;
  placeholderText?: string;
  value: unknown;
  valueMode: 'typed' | 'string';
  layout: 'grid' | 'rows';
  isPro: boolean;
  secretState?: SecretFieldState;
  isClearing: boolean;
  tagsText?: string;
  recordingKey: string | null;
  occupiedKeys?: Record<string, Array<{ source: string; owner: string; command?: string }>>;
  onChange: (field: UnifiedFieldSpec, nextVal: unknown) => void;
  onTagsTextChange: (key: string, raw: string) => void;
  onSetRecordingKey: (key: string | null) => void;
  onToggleClearSecret?: (key: string, nextClear: boolean) => void;
}

function SecretFieldControl({
  field: f,
  inputId,
  placeholderText,
  strVal,
  secState,
  isClearing,
  onChange,
  onToggleClearSecret,
}: {
  field: UnifiedFieldSpec;
  inputId: string;
  placeholderText?: string;
  strVal: string;
  secState?: SecretFieldState;
  isClearing: boolean;
  onChange: (field: UnifiedFieldSpec, nextVal: unknown) => void;
  onToggleClearSecret?: (key: string, nextClear: boolean) => void;
}) {
  const { t } = useI18n();
  const placeholder = isClearing
    ? t('ext.secretClearPlaceholder')
    : secState?.configured
      ? t('ext.secretKeepPlaceholder')
      : placeholderText || t('ext.secretNewPlaceholder');
  return (
    <div class="stack" style={{ gap: '6px' }}>
      <input
        id={inputId}
        type="password"
        autoComplete="new-password"
        disabled={Boolean(f.readonly) || isClearing}
        placeholder={placeholder}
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

function SelectFieldControl({
  field: f,
  labelText,
  inputId,
  val,
  strVal,
  valueMode,
  layout,
  onChange,
}: {
  field: UnifiedFieldSpec;
  labelText: string;
  inputId: string;
  val: unknown;
  strVal: string;
  valueMode: 'typed' | 'string';
  layout: 'grid' | 'rows';
  onChange: (field: UnifiedFieldSpec, nextVal: unknown) => void;
}) {
  const { locale, t } = useI18n();
  const normOpts = (f.options || []).map(normalizeOptionChoice);
  if (isSegmentedSelect(f, val, layout, locale)) {
    return (
      <fieldset class="seg-group full" aria-label={labelText}>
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
      </fieldset>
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

function KeybindingFieldControl({
  field: f,
  inputId,
  placeholderText,
  strVal,
  isPro,
  recordingKey,
  occupiedKeys,
  onChange,
  onSetRecordingKey,
}: {
  field: UnifiedFieldSpec;
  inputId: string;
  placeholderText?: string;
  strVal: string;
  isPro: boolean;
  recordingKey: string | null;
  occupiedKeys?: Record<string, Array<{ source: string; owner: string; command?: string }>>;
  onChange: (field: UnifiedFieldSpec, nextVal: unknown) => void;
  onSetRecordingKey: (key: string | null) => void;
}) {
  const { t } = useI18n();
  const isRec = recordingKey === f.key;
  const nk = normalizeKeyToken(strVal);
  const displayKey = formatMpvKeyDisplay(strVal);
  const hits = nk && occupiedKeys ? occupiedKeys[nk] || [] : [];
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
              <span class="badge small" style={{ fontFamily: 'monospace' }}>
                {displayKey}
              </span>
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
              onClick={() => onSetRecordingKey(isRec ? null : f.key)}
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

function RangeFieldControl({
  field: f,
  inputId,
  val,
  strVal,
  valueMode,
  onChange,
}: {
  field: UnifiedFieldSpec;
  inputId: string;
  val: unknown;
  strVal: string;
  valueMode: 'typed' | 'string';
  onChange: (field: UnifiedFieldSpec, nextVal: unknown) => void;
}) {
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
      <span class="badge">
        {strVal || String(numVal)}
        {f.unit || ''}
      </span>
    </div>
  );
}

function ColorFieldControl({
  field: f,
  labelText,
  inputId,
  placeholderText,
  strVal,
  onChange,
}: {
  field: UnifiedFieldSpec;
  labelText: string;
  inputId: string;
  placeholderText?: string;
  strVal: string;
  onChange: (field: UnifiedFieldSpec, nextVal: unknown) => void;
}) {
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

export function FormFieldControl({
  field: f,
  labelText,
  inputId,
  placeholderText,
  value: val,
  valueMode,
  layout,
  isPro,
  secretState: secState,
  isClearing,
  tagsText,
  recordingKey,
  occupiedKeys,
  onChange,
  onTagsTextChange,
  onSetRecordingKey,
  onToggleClearSecret,
}: FormFieldControlProps) {
  const { t } = useI18n();
  const strVal = val === undefined || val === null ? '' : String(val);

  if (f.type === 'bool') {
    const checked = valueMode === 'string' ? strVal === 'yes' || strVal === 'true' : Boolean(val);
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
    return (
      <RangeFieldControl
        field={f}
        inputId={inputId}
        val={val}
        strVal={strVal}
        valueMode={valueMode}
        onChange={onChange}
      />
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
          onChange(f, valueMode === 'string' ? raw : raw === '' ? null : Number(raw));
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
      <SecretFieldControl
        field={f}
        inputId={inputId}
        placeholderText={placeholderText}
        strVal={strVal}
        secState={secState}
        isClearing={isClearing}
        onChange={onChange}
        onToggleClearSecret={onToggleClearSecret}
      />
    );
  }

  if (f.type === 'color') {
    return (
      <ColorFieldControl
        field={f}
        labelText={labelText}
        inputId={inputId}
        placeholderText={placeholderText}
        strVal={strVal}
        onChange={onChange}
      />
    );
  }

  if (f.type === 'select' && (f.options?.length ?? 0) > 0) {
    return (
      <SelectFieldControl
        field={f}
        labelText={labelText}
        inputId={inputId}
        val={val}
        strVal={strVal}
        valueMode={valueMode}
        layout={layout}
        onChange={onChange}
      />
    );
  }

  if (f.type === 'tags') {
    const curText = tagsText ?? (Array.isArray(val) ? (val as string[]).join('\n') : strVal);
    return (
      <textarea
        id={inputId}
        rows={3}
        readOnly={Boolean(f.readonly)}
        placeholder={placeholderText}
        value={curText}
        onInput={(e) => {
          const raw = (e.target as HTMLTextAreaElement).value;
          onTagsTextChange(f.key, raw);
          const items = raw
            .split(/[\n,]/)
            .map((s) => s.trim())
            .filter(Boolean);
          onChange(f, valueMode === 'string' ? items.join(',') : items);
        }}
      />
    );
  }

  if (f.type === 'keybinding') {
    return (
      <KeybindingFieldControl
        field={f}
        inputId={inputId}
        placeholderText={placeholderText}
        strVal={strVal}
        isPro={isPro}
        recordingKey={recordingKey}
        occupiedKeys={occupiedKeys}
        onChange={onChange}
        onSetRecordingKey={onSetRecordingKey}
      />
    );
  }

  return (
    <div class="stack" style={{ gap: '4px' }}>
      <input
        id={inputId}
        type="text"
        readOnly
        value={typeof val === 'object' ? JSON.stringify(val) : strVal}
      />
      <span class="small muted">{t('ext.unknownControl', { type: f.type })}</span>
    </div>
  );
}

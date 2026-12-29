import { useEffect, useRef, useState } from 'preact/hooks';
import { pickLocalizedField, useI18n } from '../i18n';
import { FormFieldControl, hasLabelledControlId } from './FormFieldControl';
import { eventToMpvKey, type FieldGroupSpec, type SecretFieldState, type UnifiedFieldSpec } from './types';

let formRendererSeq = 0;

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

  const valuesRef = useRef(values);
  valuesRef.current = values;
  const lastResetKeyRef = useRef(resetKey);

  // Keep raw textarea text synced for typed tags fields
  useEffect(() => {
    lastResetKeyRef.current = resetKey;
    const curValues = valuesRef.current;
    const next: Record<string, string> = {};
    for (const f of fields) {
      if (f.type === 'tags') {
        const cur = curValues[f.key];
        next[f.key] = Array.isArray(cur) ? (cur as string[]).join('\n') : typeof cur === 'string' ? cur : '';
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

  const ungrouped: UnifiedFieldSpec[] = [];
  const byGroup: Record<string, UnifiedFieldSpec[]> = {};
  for (const g of groups) byGroup[g.id] = [];

  for (const f of fields) {
    const bucket = f.group ? byGroup[f.group] : undefined;
    if (bucket) {
      bucket.push(f);
    } else {
      ungrouped.push(f);
    }
  }

  const makeInputId = (key: string) => `${idPrefixRef.current}-${key.replace(/[^a-zA-Z0-9_-]/g, '_')}`;

  const renderSecretBadge = (secState: SecretFieldState | undefined, isClearing: boolean) => (
    <span class={secState?.configured ? 'badge ok' : 'badge'}>
      {isClearing
        ? t('ext.secretClearing')
        : secState?.configured
          ? `${secState.source === 'env' ? t('ext.secretEnv') : t('ext.secretSet')}${secState.maskedHint ? ` ${secState.maskedHint}` : ''}`
          : t('ext.secretUnset')}
    </span>
  );

  const renderControl = (
    f: UnifiedFieldSpec,
    labelText: string,
    inputId: string,
    placeholderText?: string,
  ) => (
    <FormFieldControl
      field={f}
      labelText={labelText}
      inputId={inputId}
      placeholderText={placeholderText}
      value={values[f.key]}
      valueMode={valueMode}
      layout={layout}
      isPro={isPro}
      secretState={f.secretState || secretStates?.[f.key]}
      isClearing={Boolean(clearSecrets[f.key])}
      tagsText={tagsText[f.key]}
      recordingKey={recordingKey}
      occupiedKeys={occupiedKeys}
      onChange={onChange}
      onTagsTextChange={(k, raw) => setTagsText((prev) => ({ ...prev, [k]: raw }))}
      onSetRecordingKey={setRecordingKey}
      onToggleClearSecret={onToggleClearSecret}
    />
  );

  const renderFieldList = (list: UnifiedFieldSpec[]) => {
    if (layout === 'rows') {
      return (
        <div class="stack">
          {list.map((f) => {
            const inputId = makeInputId(f.key);
            const labelText = pickLocalizedField(f.label, f.l10n, 'label', locale);
            const descText = f.description
              ? pickLocalizedField(f.description, f.l10n, 'description', locale)
              : undefined;
            const phText = f.placeholder
              ? pickLocalizedField(f.placeholder, f.l10n, 'placeholder', locale)
              : undefined;
            const secState = f.secretState || secretStates?.[f.key];
            const isClearing = Boolean(clearSecrets[f.key]);
            const ferr = fieldErrors[f.key];
            const unitSuffix = f.unit && f.type !== 'range' ? ` (${f.unit})` : '';
            const labelled = hasLabelledControlId(f, values[f.key], layout, locale, isPro);
            return (
              <div
                key={f.key}
                class="row between"
                style={{ padding: '8px 0', borderBottom: '1px solid var(--border)', gap: '12px' }}
              >
                <div style={{ flex: '1 1 260px' }}>
                  <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
                    {labelled ? (
                      <label htmlFor={inputId}>
                        <strong>
                          {labelText}
                          {unitSuffix}
                        </strong>
                      </label>
                    ) : (
                      <strong>
                        {labelText}
                        {unitSuffix}
                      </strong>
                    )}
                    {isPro && <code class="small muted">{f.key}</code>}
                    {isPro && f.source && <span class="badge">{f.source}</span>}
                    {f.type === 'secret' && renderSecretBadge(secState, isClearing)}
                  </div>
                  {descText && <div class="small muted">{descText}</div>}
                  {ferr && (
                    <div class="small" role="alert" style={{ color: 'var(--err-text)' }}>
                      {ferr}
                    </div>
                  )}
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
      <div
        style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(270px, 1fr))', gap: '14px' }}
      >
        {list.map((f) => {
          const inputId = makeInputId(f.key);
          const labelText = pickLocalizedField(f.label, f.l10n, 'label', locale);
          const descText = f.description
            ? pickLocalizedField(f.description, f.l10n, 'description', locale)
            : undefined;
          const phText = f.placeholder
            ? pickLocalizedField(f.placeholder, f.l10n, 'placeholder', locale)
            : undefined;
          const secState = f.secretState || secretStates?.[f.key];
          const isClearing = Boolean(clearSecrets[f.key]);
          const ferr = fieldErrors[f.key];
          const unitSuffix = f.unit && f.type !== 'range' ? ` (${f.unit})` : '';
          const labelled = hasLabelledControlId(f, values[f.key], layout, locale, isPro);
          return (
            <div key={f.key} class="stack" style={{ gap: '6px' }}>
              <div class="row between">
                {labelled ? (
                  <label class="small" htmlFor={inputId}>
                    {labelText}
                    {unitSuffix}
                  </label>
                ) : (
                  <span class="small">
                    {labelText}
                    {unitSuffix}
                  </span>
                )}
                {f.type === 'secret' && renderSecretBadge(secState, isClearing)}
              </div>
              {renderControl(f, labelText, inputId, phText)}
              {descText && <div class="small muted">{descText}</div>}
              {ferr && (
                <div class="small" role="alert" style={{ color: 'var(--err-text)' }}>
                  {ferr}
                </div>
              )}
            </div>
          );
        })}
      </div>
    );
  };

  return (
    <div class="stack">
      {ungrouped.length > 0 &&
        (layout === 'grid' ? (
          <div class="card stack">{renderFieldList(ungrouped)}</div>
        ) : (
          renderFieldList(ungrouped)
        ))}
      {groups.map((grp) => {
        const grpFields = byGroup[grp.id] || [];
        if (grpFields.length === 0) return null;
        const grpLabel = pickLocalizedField(grp.label, grp.l10n, 'label', locale);
        const grpDesc = grp.description
          ? pickLocalizedField(grp.description, grp.l10n, 'description', locale)
          : undefined;
        if (grp.collapsible) {
          return (
            <details key={grp.id} class={layout === 'grid' ? 'card stack' : 'disclosure'} open={false}>
              <summary style={{ cursor: 'pointer', fontWeight: 600, fontSize: '14.5px' }}>
                {grpLabel}
                {grpDesc && (
                  <span class="small muted" style={{ fontWeight: 400, marginLeft: '8px' }}>
                    {grpDesc}
                  </span>
                )}
              </summary>
              <div style={{ marginTop: '12px' }}>{renderFieldList(grpFields)}</div>
            </details>
          );
        }
        return (
          <div
            key={grp.id}
            class={layout === 'grid' ? 'card stack' : 'stack'}
            style={layout === 'rows' ? { marginTop: '10px' } : undefined}
          >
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

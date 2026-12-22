import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { adminGet, adminPost } from './api';
import { DiffView } from './DiffView';
import {
  normalizeOptionChoice,
  type CASConflictPayload,
  type ExtensionDecl,
  type FileRevision,
  type OptionChoice,
  type SecretFieldState,
} from '../shared/types';

interface FieldSpec {
  key: string;
  label: string;
  description?: string;
  placeholder?: string;
  type: string; // bool | number | range | string | secret | color | select | tags (or unknown future type)
  default?: unknown;
  min?: number;
  max?: number;
  step?: number;
  unit?: string;
  live?: boolean;
  readonly?: boolean;
  options?: (string | OptionChoice)[];
}

interface GroupSpec {
  id: string;
  title: string;
  fields: FieldSpec[];
}

interface StatusItemSpec {
  label: string;
  value: string;
}

interface ActionSpec {
  id: string;
  label: string;
  description?: string;
  variant?: 'default' | 'primary' | 'danger';
  passDraftValues?: boolean;
}

interface ExtSchemaResp {
  protocolVersion?: string;
  schemaVersion?: number;
  pluginId: string;
  displayName: string;
  configFile?: string;
  configMode?: string;
  statusItems?: StatusItemSpec[];
  actions?: ActionSpec[];
  values: Record<string, unknown>;
  secretState?: Record<string, SecretFieldState>;
  fileRevision?: FileRevision;
  resolvedConfigPath?: string;
  groups: GroupSpec[];
}

function normalizeColorHex(v: string): string {
  const s = v.trim();
  if (/^#[0-9a-fA-F]{6}$/.test(s)) return s;
  if (/^#[0-9a-fA-F]{8}$/.test(s)) return s.slice(0, 7);
  return '#ffffff';
}

export default function ExtPanel({
  instanceId,
  ext,
}: {
  instanceId: string;
  ext: ExtensionDecl;
}) {
  const [schema, setSchema] = useState<ExtSchemaResp | null>(null);
  const [values, setValues] = useState<Record<string, unknown>>({});
  const [savedValues, setSavedValues] = useState<Record<string, unknown>>({});
  const [tagsText, setTagsText] = useState<Record<string, string>>({});
  const [clearSecrets, setClearSecrets] = useState<Record<string, boolean>>({});
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [rev, setRev] = useState<FileRevision | undefined>(undefined);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [runningAction, setRunningAction] = useState<string>('');
  const [msg, setMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);
  const [conflict, setConflict] = useState<CASConflictPayload | null>(null);

  const canTune = Boolean(ext.capabilities?.adminTune);
  const canSave = Boolean(ext.capabilities?.adminSave && ext.configFile);
  const canAction = Boolean(ext.capabilities?.adminAction);

  const secretKeys = useMemo(() => {
    const s = new Set<string>(Object.keys(schema?.secretState || {}));
    for (const grp of schema?.groups || []) {
      for (const f of grp.fields) {
        if (f.type === 'secret') s.add(f.key);
      }
    }
    return s;
  }, [schema]);

  const isDirty = useMemo(() => {
    if (Object.values(clearSecrets).some(Boolean)) return true;
    return JSON.stringify(values) !== JSON.stringify(savedValues);
  }, [values, savedValues, clearSecrets]);

  const clientSeqRef = useRef(0);
  const pendingPatchRef = useRef<Record<string, unknown>>({});
  const throttleTimerRef = useRef<number | null>(null);
  const inFlightRef = useRef(false);

  const basePath = `/api/admin/ext/${encodeURIComponent(instanceId)}/${ext.pluginId}`;

  const hydrateFromSchema = (data: ExtSchemaResp) => {
    const nextVals: Record<string, unknown> = { ...(data.values || {}) };
    const nextTags: Record<string, string> = {};
    for (const grp of data.groups || []) {
      for (const f of grp.fields) {
        if (f.type === 'secret') {
          nextVals[f.key] = '';
        } else if (f.type === 'tags') {
          const cur = nextVals[f.key];
          nextTags[f.key] = Array.isArray(cur) ? (cur as string[]).join('\n') : '';
        }
      }
    }
    setSchema(data);
    setValues(nextVals);
    setSavedValues({ ...nextVals });
    setTagsText(nextTags);
    setClearSecrets({});
    setFieldErrors({});
    setRev(data.fileRevision);
  };

  const loadSchema = async () => {
    setLoading(true);
    setMsg(null);
    setConflict(null);
    try {
      const data = await adminGet<ExtSchemaResp>(`${basePath}/schema`);
      hydrateFromSchema(data);
    } catch (e) {
      setMsg({ kind: 'err', text: `加载扩展配置失败: ${(e as Error).message}` });
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadSchema();
    return () => {
      if (throttleTimerRef.current !== null) {
        window.clearTimeout(throttleTimerRef.current);
        throttleTimerRef.current = null;
      }
      pendingPatchRef.current = {};
    };
  }, [instanceId, ext.pluginId]);

  const flushLiveTune = async (): Promise<boolean> => {
    if (inFlightRef.current || !canTune) return true;
    const keys = Object.keys(pendingPatchRef.current);
    if (keys.length === 0) return true;

    const patch = { ...pendingPatchRef.current };
    pendingPatchRef.current = {};
    const seq = ++clientSeqRef.current;
    inFlightRef.current = true;
    let ok = true;
    try {
      // Frozen ext-v1 flat JSON payload (single RPC, zero wrapper!)
      await adminPost(`${basePath}/tune`, { ...patch, clientSeq: seq });
    } catch (e) {
      ok = false;
      setMsg({ kind: 'err', text: `实时预览失败: ${(e as Error).message}` });
    } finally {
      inFlightRef.current = false;
      if (Object.keys(pendingPatchRef.current).length > 0) {
        if (throttleTimerRef.current !== null) {
          window.clearTimeout(throttleTimerRef.current);
        }
        throttleTimerRef.current = window.setTimeout(() => {
          throttleTimerRef.current = null;
          void flushLiveTune();
        }, 80);
      }
    }
    return ok;
  };

  const updateField = (field: FieldSpec, nextVal: unknown) => {
    if (field.readonly) return;
    setValues((prev) => ({ ...prev, [field.key]: nextVal }));
    if (fieldErrors[field.key]) {
      setFieldErrors((prev) => {
        const copy = { ...prev };
        delete copy[field.key];
        return copy;
      });
    }
    if (field.type === 'secret' && String(nextVal || '').trim() !== '') {
      setClearSecrets((prev) => ({ ...prev, [field.key]: false }));
    }
    if (field.live && canTune && field.type !== 'secret') {
      pendingPatchRef.current[field.key] = nextVal;
      if (throttleTimerRef.current === null) {
        throttleTimerRef.current = window.setTimeout(() => {
          throttleTimerRef.current = null;
          void flushLiveTune();
        }, 100);
      }
    }
  };

  const resetDraft = async () => {
    setValues({ ...savedValues });
    setClearSecrets({});
    setFieldErrors({});
    const restoredTags: Record<string, string> = {};
    for (const grp of schema?.groups || []) {
      for (const f of grp.fields) {
        if (f.type === 'tags') {
          const cur = savedValues[f.key];
          restoredTags[f.key] = Array.isArray(cur) ? (cur as string[]).join('\n') : '';
        }
      }
    }
    setTagsText(restoredTags);
    if (canTune && schema) {
      const liveRestore: Record<string, unknown> = {};
      for (const grp of schema.groups) {
        for (const f of grp.fields) {
          if (f.live && f.type !== 'secret' && f.key in savedValues) {
            liveRestore[f.key] = savedValues[f.key];
          }
        }
      }
      pendingPatchRef.current = liveRestore;
      const ok = await flushLiveTune();
      if (!ok) return;
    }
    setMsg({ kind: 'ok', text: '已撤销未保存修改并恢复实时画面' });
  };

  const saveConfig = async (overrideRev?: FileRevision) => {
    if (!canSave) return;
    setSaving(true);
    setMsg(null);
    setConflict(null);
    setFieldErrors({});
    try {
      const clearList = Object.entries(clearSecrets)
        .filter(([, on]) => on)
        .map(([k]) => k);
      const resp = await adminPost<{
        ok: boolean;
        path: string;
        fileRevision: FileRevision;
        reloadedCount?: number;
        reloadErrors?: string[];
      }>(`${basePath}/save`, {
        values,
        clearSecrets: clearList.length > 0 ? clearList : undefined,
        expectedRevision: overrideRev ?? rev,
      });
      const reloadInfo = resp.reloadErrors?.length
        ? `（部分窗口热重载警告：${resp.reloadErrors.join('; ')}）`
        : `（已热重载 ${resp.reloadedCount ?? 1} 个匹配实例）`;
      await loadSchema();
      setRev(resp.fileRevision);
      setMsg({ kind: 'ok', text: `已原子保存至 ${resp.path} ${reloadInfo}` });
    } catch (e) {
      const err = e as Error & {
        status?: number;
        body?: CASConflictPayload & { fieldErrors?: Record<string, string>; errors?: string[] };
      };
      if (err.status === 409 && err.body) {
        setConflict(err.body);
      } else {
        if (err.body?.fieldErrors) {
          setFieldErrors(err.body.fieldErrors);
        }
        const detail = err.body?.errors?.length ? err.body.errors.join('；') : err.message;
        setMsg({ kind: 'err', text: `保存失败: ${detail}` });
      }
    } finally {
      setSaving(false);
    }
  };

  const runAction = async (act: ActionSpec) => {
    if (!canAction) return;
    setRunningAction(act.id);
    setMsg(null);
    setFieldErrors({});
    try {
      const res = await adminPost<{
        ok: boolean;
        message: string;
        fieldErrors?: Record<string, string>;
        refreshSchema?: boolean;
      }>(`${basePath}/action`, {
        actionId: act.id,
        draftValues: act.passDraftValues ? values : undefined,
      });
      if (res.fieldErrors) {
        setFieldErrors(res.fieldErrors);
      }
      if (res.refreshSchema) {
        await loadSchema();
      }
      setMsg({ kind: res.ok ? 'ok' : 'err', text: res.message || (res.ok ? '操作完成' : '操作失败') });
    } catch (e) {
      const err = e as Error & { body?: { fieldErrors?: Record<string, string>; errors?: string[] } };
      if (err.body?.fieldErrors) {
        setFieldErrors(err.body.fieldErrors);
      }
      const detail = err.body?.errors?.length ? err.body.errors.join('；') : err.message;
      setMsg({ kind: 'err', text: `动作执行失败: ${detail}` });
    } finally {
      setRunningAction('');
    }
  };

  if (loading) return <div class="card muted">正在加载 {ext.displayName} 扩展表单...</div>;
  if (!schema) return <div class="card banner err">{msg?.text || '无法加载扩展 Schema'}</div>;

  const hasAnySecret = secretKeys.size > 0 || schema.configMode === '0600';

  return (
    <div class="stack">
      <div class="card stack">
        <div class="row between">
          <div>
            <h2 style={{ margin: '0 0 4px' }}>{schema.displayName}</h2>
            <div class="small muted">
              <code>{schema.pluginId}</code>
              {schema.resolvedConfigPath || schema.configFile
                ? ` · ${schema.resolvedConfigPath || schema.configFile}`
                : ' · 仅实时调参'}
              {hasAnySecret && ' · 0600 凭证保护'}
            </div>
          </div>
          <div class="row">
            {isDirty && <span class="badge warn">有未保存修改</span>}
            <button onClick={() => void resetDraft()} disabled={saving || !isDirty}>撤销草稿</button>
            {canSave && (
              <button class="primary" onClick={() => void saveConfig()} disabled={saving}>
                {saving ? '保存中...' : '保存至配置文件'}
              </button>
            )}
          </div>
        </div>

        {schema.schemaVersion && schema.schemaVersion > 1 && (
          <div class="banner small">
            此插件返回了更新版本的扩展 Schema（v{schema.schemaVersion}），未知控件将自动以只读降级显示。
          </div>
        )}

        {schema.statusItems && schema.statusItems.length > 0 && (
          <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
            {schema.statusItems.map((st, idx) => (
              <span key={idx} class="badge">
                {st.label}：{st.value}
              </span>
            ))}
          </div>
        )}

        {canAction && schema.actions && schema.actions.length > 0 && (
          <div class="row" style={{ gap: '8px', paddingTop: '6px', borderTop: '1px solid var(--border)', flexWrap: 'wrap' }}>
            {schema.actions.map((act) => (
              <button
                key={act.id}
                class={act.variant === 'danger' ? 'danger' : act.variant === 'primary' ? 'primary' : ''}
                disabled={saving || runningAction !== ''}
                title={act.description}
                onClick={() => void runAction(act)}
              >
                {runningAction === act.id ? '执行中...' : act.label}
              </button>
            ))}
          </div>
        )}
      </div>

      {msg && <div class={msg.kind === 'err' ? 'banner err' : 'banner'}>{msg.text}</div>}

      {conflict && (
        <div class="card stack" style={{ borderColor: 'var(--warn)' }}>
          <strong>检测到外部修改冲突（HTTP 409 CAS Conflict）</strong>
          <div class="small muted">
            目标文件在你读取后已被其他程序修改。你的当前草稿已安全保留，请选择处理方式：
          </div>
          {conflict.secretsRedacted ? (
            <div class="banner small">
              此配置文件含敏感凭证（secret），出于安全考虑已自动脱敏隐藏磁盘原文与 Diff。
            </div>
          ) : conflict.diskDiffFromExpected ? (
            <DiffView diff={conflict.diskDiffFromExpected} title="磁盘现状与当前草稿差异" />
          ) : (
            <pre class="small" style={{ background: '#0c0f15', padding: '10px', borderRadius: '8px', overflow: 'auto', maxHeight: '180px' }}>
              {conflict.currentDiskText || '(磁盘文件已为空或被删除)'}
            </pre>
          )}
          <div class="row">
            <button onClick={() => void loadSchema()}>1. 放弃草稿并重载磁盘最新态</button>
            <button class="primary" onClick={() => void saveConfig(conflict.actualRevision)}>
              2. 自动快照后强制覆盖磁盘
            </button>
            <button
              onClick={() => {
                const safeCopy: Record<string, unknown> = {};
                for (const [k, v] of Object.entries(values)) {
                  if (!secretKeys.has(k)) safeCopy[k] = v;
                }
                const ta = document.createElement('textarea');
                ta.value = JSON.stringify(safeCopy, null, 2);
                document.body.appendChild(ta);
                ta.select();
                document.execCommand('copy');
                document.body.removeChild(ta);
                setMsg({
                  kind: 'ok',
                  text: secretKeys.size > 0
                    ? '已复制当前草稿 JSON（已自动剔除全部 secret 字段）'
                    : '已复制当前草稿 JSON 供手动合并',
                });
              }}
            >
              3. 复制当前配置 JSON
            </button>
          </div>
        </div>
      )}

      {schema.groups.map((grp) => (
        <div key={grp.id} class="card stack">
          <h3 style={{ margin: 0, fontSize: '15px' }}>{grp.title}</h3>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(270px, 1fr))', gap: '14px' }}>
            {grp.fields.map((f) => {
              const val = values[f.key];
              const ferr = fieldErrors[f.key];
              const secState = schema.secretState?.[f.key];
              const isClearing = Boolean(clearSecrets[f.key]);
              const normOpts = (f.options || []).map(normalizeOptionChoice);

              return (
                <div key={f.key} class="stack" style={{ gap: '6px' }}>
                  <div class="row between">
                    <label class="small">
                      {f.label}
                      {f.unit && f.type !== 'range' ? ` (${f.unit})` : ''}
                    </label>
                    {f.type === 'range' && (
                      <span class="badge">
                        {String(val ?? '')}{f.unit || ''}
                      </span>
                    )}
                    {f.type === 'secret' && (
                      <span class={secState?.configured ? 'badge ok' : 'badge'}>
                        {isClearing
                          ? '待清空'
                          : secState?.configured
                            ? `${secState.source === 'env' ? '环境变量' : '已配置'}${secState.maskedHint ? ` ${secState.maskedHint}` : ''}`
                            : '未配置'}
                      </span>
                    )}
                  </div>

                  {f.type === 'bool' ? (
                    <label class="row small">
                      <input
                        type="checkbox"
                        disabled={Boolean(f.readonly)}
                        checked={Boolean(val)}
                        onChange={(e) => updateField(f, (e.target as HTMLInputElement).checked)}
                      />
                      <span>{val ? '已开启' : '已关闭'}</span>
                    </label>
                  ) : f.type === 'range' ? (
                    <input
                      type="range"
                      disabled={Boolean(f.readonly)}
                      min={f.min}
                      max={f.max}
                      step={f.step ?? 1}
                      value={Number(val ?? f.min ?? 0)}
                      onInput={(e) => updateField(f, Number((e.target as HTMLInputElement).value))}
                    />
                  ) : f.type === 'number' ? (
                    <input
                      type="number"
                      disabled={Boolean(f.readonly)}
                      min={f.min}
                      max={f.max}
                      step={f.step ?? 'any'}
                      placeholder={f.placeholder}
                      value={val === undefined || val === null ? '' : String(val)}
                      onInput={(e) => {
                        const raw = (e.target as HTMLInputElement).value;
                        updateField(f, raw === '' ? null : Number(raw));
                      }}
                    />
                  ) : f.type === 'string' ? (
                    <input
                      type="text"
                      readOnly={Boolean(f.readonly)}
                      placeholder={f.placeholder}
                      value={String(val ?? '')}
                      onInput={(e) => updateField(f, (e.target as HTMLInputElement).value)}
                    />
                  ) : f.type === 'secret' ? (
                    <div class="stack" style={{ gap: '6px' }}>
                      <input
                        type="password"
                        autoComplete="new-password"
                        disabled={Boolean(f.readonly) || isClearing}
                        placeholder={
                          isClearing
                            ? '保存后将清空磁盘中的密钥'
                            : secState?.configured
                              ? '留空保留原值；输入新值覆盖'
                              : (f.placeholder || '输入密钥（写只保护）')
                        }
                        value={String(val ?? '')}
                        onInput={(e) => updateField(f, (e.target as HTMLInputElement).value)}
                      />
                      {secState?.configured && secState.source !== 'env' && !f.readonly && (
                        <div class="row">
                          <button
                            type="button"
                            class={isClearing ? 'primary' : 'danger'}
                            onClick={() => {
                              const nextClear = !isClearing;
                              setClearSecrets((prev) => ({ ...prev, [f.key]: nextClear }));
                              if (nextClear) {
                                setValues((prev) => ({ ...prev, [f.key]: '' }));
                              }
                            }}
                          >
                            {isClearing ? '取消清空' : '清空磁盘密钥'}
                          </button>
                        </div>
                      )}
                    </div>
                  ) : f.type === 'color' ? (
                    <div class="row" style={{ gap: '8px' }}>
                      <input
                        type="color"
                        disabled={Boolean(f.readonly)}
                        style={{ width: '44px', padding: '2px', height: '34px' }}
                        value={normalizeColorHex(String(val ?? '#ffffff'))}
                        onInput={(e) => updateField(f, (e.target as HTMLInputElement).value)}
                      />
                      <input
                        type="text"
                        readOnly={Boolean(f.readonly)}
                        placeholder={f.placeholder || '#RRGGBB'}
                        value={String(val ?? '')}
                        onInput={(e) => updateField(f, (e.target as HTMLInputElement).value)}
                      />
                    </div>
                  ) : f.type === 'select' ? (
                    <select
                      disabled={Boolean(f.readonly)}
                      value={String(val ?? '')}
                      onChange={(e) => {
                        const raw = (e.target as HTMLSelectElement).value;
                        const matched = normOpts.find((opt) => String(opt.value) === raw);
                        updateField(f, matched ? matched.value : raw);
                      }}
                    >
                      {normOpts.map((opt) => (
                        <option key={String(opt.value)} value={String(opt.value)}>{opt.label}</option>
                      ))}
                    </select>
                  ) : f.type === 'tags' ? (
                    <textarea
                      rows={2}
                      readOnly={Boolean(f.readonly)}
                      placeholder={f.placeholder}
                      value={tagsText[f.key] ?? (Array.isArray(val) ? (val as string[]).join('\n') : '')}
                      onInput={(e) => {
                        const raw = (e.target as HTMLTextAreaElement).value;
                        setTagsText((prev) => ({ ...prev, [f.key]: raw }));
                        const arr = raw.split(/[\n,]/).map((s) => s.trim()).filter(Boolean);
                        updateField(f, arr);
                      }}
                    />
                  ) : (
                    <div class="stack" style={{ gap: '4px' }}>
                      <input type="text" readOnly value={typeof val === 'object' ? JSON.stringify(val) : String(val ?? '')} />
                      <span class="small muted">未知控件类型（{f.type}），已只读降级显示</span>
                    </div>
                  )}

                  {f.description && <div class="small muted">{f.description}</div>}
                  {ferr && <div class="small" style={{ color: '#ff8a8a' }}>{ferr}</div>}
                </div>
              );
            })}
          </div>
        </div>
      ))}
    </div>
  );
}

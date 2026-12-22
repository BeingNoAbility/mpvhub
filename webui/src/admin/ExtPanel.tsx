import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { adminGet, adminPost } from './api';
import { DiffView } from './DiffView';
import type { CASConflictPayload, ExtensionDecl, FileRevision } from '../shared/types';

interface FieldSpec {
  key: string;
  label: string;
  type: 'bool' | 'range' | 'string' | 'select' | 'tags';
  min?: number;
  max?: number;
  step?: number;
  live?: boolean;
  options?: { value: string | number; label: string }[];
}

interface GroupSpec {
  id: string;
  title: string;
  fields: FieldSpec[];
}

interface ExtSchemaResp {
  pluginId: string;
  displayName: string;
  configFile: string;
  tuneEndpoint?: string;
  values: Record<string, unknown>;
  fileRevision?: FileRevision;
  resolvedConfigPath?: string;
  groups: GroupSpec[];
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
  const [rev, setRev] = useState<FileRevision | undefined>(undefined);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [msg, setMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);
  const [conflict, setConflict] = useState<(CASConflictPayload & { diskDiffFromExpected?: string }) | null>(null);

  const isDirty = useMemo(() => JSON.stringify(values) !== JSON.stringify(savedValues), [values, savedValues]);

  const clientSeqRef = useRef(0);
  const pendingPatchRef = useRef<Record<string, unknown>>({});
  const throttleTimerRef = useRef<number | null>(null);
  const inFlightRef = useRef(false);

  const basePath = `/api/admin/ext/${encodeURIComponent(instanceId)}/${ext.pluginId}`;

  const loadSchema = async () => {
    setLoading(true);
    setMsg(null);
    setConflict(null);
    try {
      const data = await adminGet<ExtSchemaResp>(`${basePath}/schema`);
      setSchema(data);
      setValues({ ...(data.values || {}) });
      setSavedValues({ ...(data.values || {}) });
      setRev(data.fileRevision);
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
    if (inFlightRef.current || !schema?.tuneEndpoint) return true;
    const keys = Object.keys(pendingPatchRef.current);
    if (keys.length === 0) return true;

    const patch = { ...pendingPatchRef.current };
    pendingPatchRef.current = {};
    const seq = ++clientSeqRef.current;
    inFlightRef.current = true;
    let ok = true;
    try {
      await adminPost(`${basePath}/tune`, {
        patch: { ...patch, clientSeq: seq },
      });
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
    setValues((prev) => ({ ...prev, [field.key]: nextVal }));
    if (field.live && schema?.tuneEndpoint) {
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
    if (schema?.tuneEndpoint) {
      const liveRestore: Record<string, unknown> = {};
      for (const grp of schema.groups) {
        for (const f of grp.fields) {
          if (f.live && f.key in savedValues) {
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
    setSaving(true);
    setMsg(null);
    setConflict(null);
    try {
      const resp = await adminPost<{ ok: boolean; path: string; fileRevision: FileRevision }>(
        `${basePath}/save`,
        {
          values,
          expectedRevision: overrideRev ?? rev,
        },
      );
      setRev(resp.fileRevision);
      setSavedValues({ ...values });
      setMsg({ kind: 'ok', text: `已原子保存至 ${resp.path} 并通知全部活跃窗口热重载` });
    } catch (e) {
      const err = e as Error & { status?: number; body?: CASConflictPayload };
      if (err.status === 409 && err.body) {
        setConflict(err.body);
      } else {
        setMsg({ kind: 'err', text: `保存失败: ${err.message}` });
      }
    } finally {
      setSaving(false);
    }
  };

  if (loading) return <div class="card muted">正在加载 {ext.displayName} 扩展表单...</div>;
  if (!schema) return <div class="card banner err">{msg?.text || '无法加载扩展 Schema'}</div>;

  return (
    <div class="stack">
      <div class="card row between">
        <div>
          <h2 style={{ margin: '0 0 4px' }}>{schema.displayName}</h2>
          <div class="small muted">
            实时调整仅作用于内存，点击「保存」才执行插件校验、CAS 锁与原子落盘（{schema.resolvedConfigPath || schema.configFile}）
          </div>
        </div>
        <div class="row">
          {isDirty && <span class="badge warn">有未保存修改</span>}
          <button onClick={() => void resetDraft()} disabled={saving || !isDirty}>撤销草稿</button>
          <button class="primary" onClick={() => void saveConfig()} disabled={saving}>
            {saving ? '保存中...' : '保存至配置文件'}
          </button>
        </div>
      </div>

      {msg && <div class={msg.kind === 'err' ? 'banner err' : 'banner'}>{msg.text}</div>}

      {conflict && (
        <div class="card stack" style={{ borderColor: 'var(--warn)' }}>
          <strong>检测到外部修改冲突（HTTP 409 CAS Conflict）</strong>
          <div class="small muted">
            目标文件在你读取后已被其他程序修改。你的当前草稿已安全保留，请选择处理方式：
          </div>
          {conflict.diskDiffFromExpected ? (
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
                const ta = document.createElement('textarea');
                ta.value = JSON.stringify(values, null, 2);
                document.body.appendChild(ta);
                ta.select();
                document.execCommand('copy');
                document.body.removeChild(ta);
                setMsg({ kind: 'ok', text: '已复制当前草稿 JSON 供手动合并' });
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
              return (
                <div key={f.key} class="stack" style={{ gap: '6px' }}>
                  <div class="row between">
                    <label class="small">{f.label}</label>
                    {f.type === 'range' && <span class="badge">{String(val ?? '')}</span>}
                  </div>
                  {f.type === 'bool' && (
                    <label class="row small">
                      <input
                        type="checkbox"
                        checked={Boolean(val)}
                        onChange={(e) => updateField(f, (e.target as HTMLInputElement).checked)}
                      />
                      <span>{val ? '已开启' : '已关闭'}</span>
                    </label>
                  )}
                  {f.type === 'range' && (
                    <input
                      type="range"
                      min={f.min}
                      max={f.max}
                      step={f.step ?? 1}
                      value={Number(val ?? f.min ?? 0)}
                      onInput={(e) => updateField(f, Number((e.target as HTMLInputElement).value))}
                    />
                  )}
                  {f.type === 'string' && (
                    <input
                      type="text"
                      value={String(val ?? '')}
                      onInput={(e) => updateField(f, (e.target as HTMLInputElement).value)}
                    />
                  )}
                  {f.type === 'select' && (
                    <select
                      value={String(val ?? '')}
                      onChange={(e) => {
                        const raw = (e.target as HTMLSelectElement).value;
                        const matched = (f.options || []).find((opt) => String(opt.value) === raw);
                        updateField(f, matched ? matched.value : raw);
                      }}
                    >
                      {(f.options || []).map((opt) => (
                        <option key={String(opt.value)} value={String(opt.value)}>{opt.label}</option>
                      ))}
                    </select>
                  )}
                  {f.type === 'tags' && (
                    <textarea
                      rows={2}
                      value={Array.isArray(val) ? (val as string[]).join('\n') : ''}
                      onInput={(e) => {
                        const raw = (e.target as HTMLTextAreaElement).value;
                        const arr = raw.split(/[\n,]/).map((s) => s.trim()).filter(Boolean);
                        updateField(f, arr);
                      }}
                    />
                  )}
                </div>
              );
            })}
          </div>
        </div>
      ))}
    </div>
  );
}

import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { adminGet, bootstrapAdminSession } from './api';
import { CompanionPanel, type CompanionStatus } from './CompanionPanel';
import type { PublicInstance } from '../shared/types';

type ExtPanelModule = typeof import('./ExtPanel');

interface AdminStatus {
  mpvConfigDir: string;
  embeddedWebUI: boolean;
  instances: PublicInstance[];
  companion: CompanionStatus;
}

type NavKey = 'overview' | 'companion' | 'mpvconf' | 'store' | `ext:${string}`;

export function App() {
  const [authState, setAuthState] = useState<'loading' | 'ready' | 'unauth'>('loading');
  const [status, setStatus] = useState<AdminStatus | null>(null);
  const [activeNav, setActiveNav] = useState<NavKey>('overview');
  const [selectedInstanceId, setSelectedInstanceId] = useState<string>('');
  const [sseBanner, setSseBanner] = useState<string>('');
  const [ExtPanelComp, setExtPanelComp] = useState<ExtPanelModule['default'] | null>(null);
  const esRef = useRef<EventSource | null>(null);
  const failCountRef = useRef(0);

  const connectSSE = () => {
    if (esRef.current) {
      esRef.current.close();
      esRef.current = null;
    }
    failCountRef.current = 0;
    setSseBanner('');
    const es = new EventSource('/api/events');
    esRef.current = es;

    es.addEventListener('snapshot', (ev) => {
      failCountRef.current = 0;
      setSseBanner('');
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        if (parsed.payload) setStatus(parsed.payload);
      } catch { /* ignore */ }
    });
    es.addEventListener('instances.changed', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        setStatus((prev) => prev ? { ...prev, instances: parsed.payload?.instances || [] } : prev);
      } catch { /* ignore */ }
    });
    es.addEventListener('companion.status', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        setStatus((prev) => prev ? { ...prev, companion: parsed.payload } : prev);
      } catch { /* ignore */ }
    });
    es.onerror = () => {
      failCountRef.current += 1;
      if (failCountRef.current >= 3) {
        es.close();
        esRef.current = null;
        setSseBanner('与 mpvhub Studio 连接已断开（可能因空闲自动退出），请在 mpv 按 Ctrl+, 或重新运行 mpvhub studio。');
      }
    };
  };

  useEffect(() => {
    const onPageHide = () => {
      if (esRef.current) {
        esRef.current.close();
        esRef.current = null;
      }
    };
    window.addEventListener('pagehide', onPageHide);

    (async () => {
      const res = await bootstrapAdminSession();
      if (!res.ok) {
        setAuthState('unauth');
        return;
      }
      setAuthState('ready');
      try {
        const st = await adminGet<AdminStatus>('/api/admin/status');
        setStatus(st);
      } catch { /* SSE snapshot will hydrate */ }
      connectSSE();
    })();

    return () => {
      window.removeEventListener('pagehide', onPageHide);
      onPageHide();
    };
  }, []);

  const instances = status?.instances || [];
  const activeInstance = useMemo(() => {
    if (instances.length === 0) return null;
    return instances.find((i) => i.instanceId === selectedInstanceId) || instances[0];
  }, [instances, selectedInstanceId]);

  useEffect(() => {
    if (activeInstance && activeInstance.instanceId !== selectedInstanceId) {
      setSelectedInstanceId(activeInstance.instanceId);
    }
  }, [activeInstance?.instanceId]);

  // Dynamically load the generic Extension Form chunk ONLY when an extension tab is opened.
  useEffect(() => {
    if (activeNav.startsWith('ext:') && !ExtPanelComp) {
      void import('./ExtPanel').then((mod) => setExtPanelComp(() => mod.default));
    }
  }, [activeNav, ExtPanelComp]);

  if (authState === 'loading') {
    return <div style={{ padding: '40px', textAlign: 'center' }} class="muted">正在建立本地安全会话...</div>;
  }

  if (authState === 'unauth') {
    return (
      <div style={{ maxWidth: '520px', margin: '80px auto', padding: '0 16px' }}>
        <div class="card stack">
          <h2 style={{ margin: 0 }}>本地会话已过期或未授权</h2>
          <p class="muted" style={{ margin: 0 }}>
            mpvhub 控制面仅接受由本机 mpv 或 CLI 签发的一次性启动令牌访问。请在 mpv 窗口按 <code>Ctrl+,</code> 或在终端运行 <code>mpvhub studio</code> 重新打开。
          </p>
        </div>
      </div>
    );
  }

  const activeExtensions = activeInstance?.extensions || [];
  const selectedExtId = activeNav.startsWith('ext:') ? activeNav.slice(4) : '';
  const selectedExt = activeExtensions.find((e) => e.pluginId === selectedExtId) || null;

  return (
    <div style={{ display: 'grid', gridTemplateColumns: '230px 1fr', minHeight: '100vh' }}>
      <aside style={{ borderRight: '1px solid var(--border)', padding: '16px', background: '#12161f' }} class="stack">
        <div>
          <div style={{ fontSize: '18px', fontWeight: 700 }}>mpvhub Studio</div>
          <div class="small muted">跨平台 mpv 控制中心</div>
        </div>

        <nav class="stack" style={{ gap: '6px' }}>
          <button
            class={activeNav === 'overview' ? 'primary' : ''}
            style={{ textAlign: 'left' }}
            onClick={() => setActiveNav('overview')}
          >
            实例概览 ({instances.length})
          </button>
          <button
            class={activeNav === 'companion' ? 'primary' : ''}
            style={{ textAlign: 'left' }}
            onClick={() => setActiveNav('companion')}
          >
            手机副屏伴侣 {status?.companion?.running ? '●' : ''}
          </button>
          <button
            class={activeNav === 'mpvconf' ? 'primary' : ''}
            style={{ textAlign: 'left' }}
            onClick={() => setActiveNav('mpvconf')}
          >
            mpv 可视化配置 (M1B)
          </button>
          <button
            class={activeNav === 'store' ? 'primary' : ''}
            style={{ textAlign: 'left' }}
            onClick={() => setActiveNav('store')}
          >
            插件与配方市场 (M2)
          </button>
        </nav>

        {activeExtensions.length > 0 && (
          <div class="stack" style={{ gap: '6px', marginTop: '8px', paddingTop: '12px', borderTop: '1px solid var(--border)' }}>
            <div class="small muted">活跃插件扩展</div>
            {activeExtensions.map((ext) => (
              <button
                key={ext.pluginId}
                class={activeNav === `ext:${ext.pluginId}` ? 'primary' : ''}
                style={{ textAlign: 'left' }}
                onClick={() => setActiveNav(`ext:${ext.pluginId}`)}
              >
                {ext.displayName}
              </button>
            ))}
          </div>
        )}
      </aside>

      <main style={{ padding: '20px', maxWidth: '1080px', width: '100%' }} class="stack">
        {sseBanner && (
          <div class="banner err row between">
            <span>{sseBanner}</span>
            <button onClick={connectSSE}>重试连接</button>
          </div>
        )}

        {instances.length > 0 && (
          <div class="card row between">
            <div class="row">
              <span class="small muted">活跃 mpv 窗口：</span>
              {instances.map((inst) => (
                <button
                  key={inst.instanceId}
                  class={activeInstance?.instanceId === inst.instanceId ? 'primary' : ''}
                  onClick={() => setSelectedInstanceId(inst.instanceId)}
                >
                  {inst.displayName}
                </button>
              ))}
            </div>
            <span class="badge ok">已连接 {instances.length} 窗口</span>
          </div>
        )}

        {activeNav === 'overview' && (
          <div class="stack">
            <div class="card stack">
              <h2 style={{ margin: 0 }}>运行概览</h2>
              <div class="row">
                <span class="badge">mpv 配置目录：{status?.mpvConfigDir || '未指定（离线模式）'}</span>
                <span class="badge ok">127.0.0.1 本地安全面</span>
                <span class="badge">活跃 mpv 实例：{instances.length}</span>
              </div>
              {instances.length === 0 ? (
                <p class="muted" style={{ margin: 0 }}>
                  尚未检测到运行中的 mpv 扩展实例。启动带插件的 mpv 播放视频后，此处会自动发现并出现对应扩展控制面板。
                </p>
              ) : (
                <div class="stack">
                  {instances.map((inst) => (
                    <div key={inst.instanceId} class="card row between" style={{ background: '#11151e' }}>
                      <div>
                        <strong>{inst.displayName}</strong>
                        <div class="small muted">mpv PID {inst.mpvPid} · 实例 {inst.instanceId}</div>
                      </div>
                      <div class="row">
                        {(inst.extensions || []).map((ext) => (
                          <button
                            key={ext.pluginId}
                            class="primary"
                            onClick={() => {
                              setSelectedInstanceId(inst.instanceId);
                              setActiveNav(`ext:${ext.pluginId}`);
                            }}
                          >
                            调参：{ext.displayName}
                          </button>
                        ))}
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        )}

        {activeNav === 'companion' && (
          <CompanionPanel
            status={status?.companion || null}
            onStatusChange={(next) => setStatus((prev) => prev ? { ...prev, companion: next } : prev)}
          />
        )}

        {activeNav === 'mpvconf' && (
          <div class="card stack">
            <h2 style={{ margin: 0 }}>mpv 无损可视化配置 & Config Doctor</h2>
            <p class="muted" style={{ margin: 0 }}>
              将在 M1B 里程碑上线：动态 `mpv --list-options` 自省、零写入 Config Doctor 体检、`[default]+include` 隔离写入、CAS/Diff/Dry-run 校验与沙盒实时预览。
            </p>
          </div>
        )}

        {activeNav === 'store' && (
          <div class="card stack">
            <h2 style={{ margin: 0 }}>Ed25519 签名插件与配方市场</h2>
            <p class="muted" style={{ margin: 0 }}>
              将在 M2 里程碑上线：防回滚/防冻结签名索引、虚拟槽位冲突求解、静态风险扫描、L1/L2/L3 表单与 4 套跨平台开箱配方。
            </p>
          </div>
        )}

        {activeNav.startsWith('ext:') && activeInstance && selectedExt && (
          ExtPanelComp
            ? <ExtPanelComp instanceId={activeInstance.instanceId} ext={selectedExt} />
            : <div class="card muted">正在按需加载扩展视图...</div>
        )}
      </main>
    </div>
  );
}

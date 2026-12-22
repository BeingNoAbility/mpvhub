import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { adminGet, bootstrapAdminSession, setAdminUnauthorizedHandler } from './api';
import { CompanionPanel, type CompanionStatus } from './CompanionPanel';
import type { PreviewStatus } from './MpvConfPanel';
import type { StoreProgress } from './StorePanel';
import type { PublicInstance } from '../shared/types';

type ExtPanelModule = typeof import('./ExtPanel');
type DoctorPanelModule = typeof import('./DoctorPanel');
type MpvConfPanelModule = typeof import('./MpvConfPanel');
type StorePanelModule = typeof import('./StorePanel');

interface AdminStatus {
  mpvConfigDir: string;
  embeddedWebUI: boolean;
  instances: PublicInstance[];
  companion: CompanionStatus;
}

type NavKey = 'overview' | 'doctor' | 'mpvconf' | 'companion' | 'store' | `ext:${string}`;

export function App() {
  const [authState, setAuthState] = useState<'loading' | 'ready' | 'unauth'>('loading');
  const [status, setStatus] = useState<AdminStatus | null>(null);
  const [activeNav, setActiveNav] = useState<NavKey>('overview');
  const [selectedInstanceId, setSelectedInstanceId] = useState<string>('');
  const [sseBanner, setSseBanner] = useState<string>('');
  const [telemetry, setTelemetry] = useState<PreviewStatus | null>(null);
  const [storeProgress, setStoreProgress] = useState<StoreProgress | null>(null);
  const [storeVersion, setStoreVersion] = useState<number>(0);
  const [pendingFix, setPendingFix] = useState<{ options: Record<string, string>; reason: string } | null>(null);
  const [ExtPanelComp, setExtPanelComp] = useState<ExtPanelModule['default'] | null>(null);
  const [DoctorPanelComp, setDoctorPanelComp] = useState<DoctorPanelModule['default'] | null>(null);
  const [MpvConfPanelComp, setMpvConfPanelComp] = useState<MpvConfPanelModule['default'] | null>(null);
  const [StorePanelComp, setStorePanelComp] = useState<StorePanelModule['default'] | null>(null);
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
    es.addEventListener('telemetry', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        if (parsed.payload) setTelemetry(parsed.payload);
      } catch { /* ignore */ }
    });
    es.addEventListener('store.progress', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        if (parsed.payload) setStoreProgress(parsed.payload);
      } catch { /* ignore */ }
    });
    es.addEventListener('store.changed', () => {
      setStoreVersion((v) => v + 1);
    });
    es.onerror = () => {
      failCountRef.current += 1;
      if (failCountRef.current >= 3) {
        es.close();
        esRef.current = null;
        setSseBanner('与 mpvhub Studio 连接已断开（可能因空闲自动退出），请在 mpv 触发 mpvhub-open 或重新运行 mpvhub studio。');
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
    setAdminUnauthorizedHandler(() => {
      onPageHide();
      setAuthState('unauth');
    });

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
      setAdminUnauthorizedHandler(null);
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

  // Dynamically load Admin feature chunks on demand so initial bundle stays minimal.
  useEffect(() => {
    if (activeNav.startsWith('ext:') && !ExtPanelComp) {
      void import('./ExtPanel').then((mod) => setExtPanelComp(() => mod.default));
    } else if (activeNav === 'doctor' && !DoctorPanelComp) {
      void import('./DoctorPanel').then((mod) => setDoctorPanelComp(() => mod.default));
    } else if (activeNav === 'mpvconf' && !MpvConfPanelComp) {
      void import('./MpvConfPanel').then((mod) => setMpvConfPanelComp(() => mod.default));
    } else if (activeNav === 'store' && !StorePanelComp) {
      void import('./StorePanel').then((mod) => setStorePanelComp(() => mod.default));
    }
  }, [activeNav, ExtPanelComp, DoctorPanelComp, MpvConfPanelComp, StorePanelComp]);

  if (authState === 'loading') {
    return <div style={{ padding: '40px', textAlign: 'center' }} class="muted">正在建立本地安全会话...</div>;
  }

  if (authState === 'unauth') {
    return (
      <div style={{ maxWidth: '520px', margin: '80px auto', padding: '0 16px' }}>
        <div class="card stack">
          <h2 style={{ margin: 0 }}>本地会话已过期或未授权</h2>
          <p class="muted" style={{ margin: 0 }}>
            mpvhub 控制面仅接受由本机 mpv 或 CLI 签发的一次性启动令牌访问。请在 mpv 触发 <code>script-message mpvhub-open</code> 或在终端运行 <code>mpvhub studio</code> 重新打开。
          </p>
        </div>
      </div>
    );
  }

  const activeExtensions = (activeInstance?.extensions || []).filter((e) => e.capabilities?.adminSchema);
  const selectedExtId = activeNav.startsWith('ext:') ? activeNav.slice(4) : '';
  const selectedExt = activeExtensions.find((e) => e.pluginId === selectedExtId) || null;

  return (
    <div class="admin-shell">
      <aside class="admin-aside stack">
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
            class={activeNav === 'doctor' ? 'primary' : ''}
            style={{ textAlign: 'left' }}
            onClick={() => setActiveNav('doctor')}
          >
            Config Doctor 体检
          </button>
          <button
            class={activeNav === 'mpvconf' ? 'primary' : ''}
            style={{ textAlign: 'left' }}
            onClick={() => setActiveNav('mpvconf')}
          >
            mpv 可视化配置
          </button>
          <button
            class={activeNav === 'companion' ? 'primary' : ''}
            style={{ textAlign: 'left' }}
            onClick={() => setActiveNav('companion')}
          >
            手机副屏伴侣 {status?.companion?.running ? '●' : ''}
          </button>
          <button
            class={activeNav === 'store' ? 'primary' : ''}
            style={{ textAlign: 'left' }}
            onClick={() => setActiveNav('store')}
          >
            插件与配方市场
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
                <div class="stack">
                  <p class="muted" style={{ margin: 0 }}>
                    尚未检测到运行中的 mpv 窗口。即使未启动播放器，也可以直接体检配置、可视化调整 mpv.conf 或浏览插件与配方市场：
                  </p>
                  <div class="row">
                    <button class="primary" onClick={() => setActiveNav('doctor')}>运行 Config Doctor 体检</button>
                    <button onClick={() => setActiveNav('store')}>浏览一键开箱配方</button>
                    <button onClick={() => setActiveNav('mpvconf')}>可视化配置 mpv</button>
                  </div>
                </div>
              ) : (
                <div class="stack">
                  {instances.map((inst) => (
                    <div key={inst.instanceId} class="card row between" style={{ background: '#11151e' }}>
                      <div>
                        <strong>{inst.displayName}</strong>
                        <div class="small muted">mpv PID {inst.mpvPid} · 实例 {inst.instanceId}</div>
                      </div>
                      <div class="row">
                        {(inst.extensions || []).filter((e) => e.capabilities?.adminSchema).map((ext) => (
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

        {activeNav === 'doctor' && (
          DoctorPanelComp
            ? (
              <DoctorPanelComp
                onProposeFix={(opts, reason) => {
                  setPendingFix({ options: opts, reason });
                  setActiveNav('mpvconf');
                }}
              />
            )
            : <div class="card muted">正在加载 Config Doctor...</div>
        )}

        {activeNav === 'mpvconf' && (
          MpvConfPanelComp
            ? (
              <MpvConfPanelComp
                instances={instances}
                activeInstance={activeInstance}
                telemetry={telemetry}
                pendingFix={pendingFix}
                onClearPendingFix={() => setPendingFix(null)}
              />
            )
            : <div class="card muted">正在加载 mpv 可视化配置...</div>
        )}

        {activeNav === 'store' && (
          StorePanelComp
            ? <StorePanelComp storeProgress={storeProgress} storeVersion={storeVersion} />
            : <div class="card muted">正在按需加载插件与配方市场...</div>
        )}

        {activeNav.startsWith('ext:') && (
          activeInstance && selectedExt
            ? (
              ExtPanelComp
                ? <ExtPanelComp instanceId={activeInstance.instanceId} ext={selectedExt} />
                : <div class="card muted">正在按需加载扩展视图...</div>
            )
            : (
              <div class="card stack">
                <strong>当前扩展所属的 mpv 窗口已退出或不可用</strong>
                <div class="small muted">请从左侧选择其他活跃 mpv 窗口，或返回控制台总览。</div>
                <div>
                  <button class="primary" onClick={() => setActiveNav('overview')}>返回总览</button>
                </div>
              </div>
            )
        )}
      </main>
    </div>
  );
}

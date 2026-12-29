import { useCallback, useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { isZhLocale, onLocaleChange, translate } from '../i18n';
import { setThemePersistHandler } from '../shared/theme';
import type { CompanionPublicInstance } from '../shared/types';
import {
  applyCompanionServerDefaults,
  bootstrapCompanionSession,
  type CompanionDefaults,
  clearCompanionCsrf,
  compGet,
  setCompanionUnauthorizedHandler,
  writeCompanionPrefsCookie,
} from './api';
import {
  type CompanionAuthState,
  type CompanionStateEnvelope,
  type ExtState,
  type FeedEntry,
  formatPairError,
  type MpvWindowState,
} from './companionTypes';

export interface UseCompanionSessionOpts {
  selectedExtId: string;
  setSelectedExtId: (id: string) => void;
  selectedEntryRef: { current: FeedEntry | null };
  activeTabIdRef: { current: string };
  draggingUntilRef: { current: number };
  refreshTabRef: { current: () => void };
  onApplyRevisionedState: (revision: number | undefined, nextState: ExtState, isPatch?: boolean) => void;
  onUnauthorizedReset: () => void;
}

interface CompanionSseRefs {
  selectedIdRef: { current: string };
  activeExtIdRef: { current: string };
  selectedEntryRef: { current: FeedEntry | null };
  activeTabIdRef: { current: string };
  draggingUntilRef: { current: number };
  refreshTabRef: { current: () => void };
  applyStateRef: { current: (revision: number | undefined, nextState: ExtState, isPatch?: boolean) => void };
  sseFailCountRef: { current: number };
  serverShutdownRef: { current: boolean };
}

function createCompanionEventSource(
  refs: CompanionSseRefs,
  callbacks: {
    closeSSE: () => void;
    setSseErr: (msg: string) => void;
    setInstances: (list: CompanionPublicInstance[]) => void;
    setOfflineReading: (v: boolean) => void;
    setSelectedId: (id: string) => void;
  },
): EventSource {
  const es = new EventSource('/api/companion/events');
  const handleInstances = (list: CompanionPublicInstance[]) => {
    refs.sseFailCountRef.current = 0;
    callbacks.setSseErr('');
    callbacks.setInstances(list);
    const curId = refs.selectedIdRef.current;
    if (curId && list.some((i) => i.instanceId === curId)) {
      callbacks.setOfflineReading(false);
      return;
    }
    if (curId && refs.selectedEntryRef.current) {
      callbacks.setOfflineReading(true);
      return;
    }
    callbacks.setOfflineReading(false);
    callbacks.setSelectedId(list[0]?.instanceId || '');
  };

  const onInstancesEvent = (ev: Event) => {
    try {
      const d = JSON.parse((ev as MessageEvent).data);
      handleInstances(d.payload?.instances || []);
    } catch {
      /* ignore */
    }
  };

  es.addEventListener('snapshot', onInstancesEvent);
  es.addEventListener('instances.changed', onInstancesEvent);
  es.addEventListener('ext.state', (ev) => {
    try {
      const d = JSON.parse((ev as MessageEvent).data);
      const p = d.payload;
      if (!p || p.windowId !== refs.selectedIdRef.current || p.pluginId !== refs.activeExtIdRef.current)
        return;
      if (Date.now() < refs.draggingUntilRef.current) return;
      if (p.patch && typeof p.patch === 'object') {
        refs.applyStateRef.current(typeof p.revision === 'number' ? p.revision : undefined, p.patch, true);
      }
    } catch {
      /* ignore */
    }
  });
  es.addEventListener('ext.invalidate', (ev) => {
    try {
      const d = JSON.parse((ev as MessageEvent).data);
      const p = d.payload;
      if (!p || p.windowId !== refs.selectedIdRef.current || p.pluginId !== refs.activeExtIdRef.current)
        return;
      const viewIds: string[] = Array.isArray(p.viewIds) ? p.viewIds : [];
      if (viewIds.length === 0 || viewIds.includes(refs.activeTabIdRef.current)) {
        refs.refreshTabRef.current();
      }
    } catch {
      /* ignore */
    }
  });
  es.addEventListener('server.shutdown', () => {
    refs.serverShutdownRef.current = true;
    callbacks.closeSSE();
    callbacks.setSseErr(translate('comp.serverShutdown'));
  });
  es.onerror = () => {
    refs.sseFailCountRef.current += 1;
    if (refs.sseFailCountRef.current >= 3) {
      callbacks.closeSSE();
      void compGet('/api/companion/session')
        .then(() => callbacks.setSseErr(translate('comp.sseLost')))
        .catch(() => callbacks.setSseErr(translate('comp.sseLost')));
    }
  };
  return es;
}

function bindCompanionLocaleCookieSync(): () => void {
  setThemePersistHandler((theme) => {
    writeCompanionPrefsCookie({ theme });
  });
  return onLocaleChange((code) => {
    if (isZhLocale(code)) {
      writeCompanionPrefsCookie({ locale: 'zh-CN' });
    } else {
      const norm = code.trim().toLowerCase().replace(/_/g, '-');
      if (norm === 'en' || norm.startsWith('en-')) {
        writeCompanionPrefsCookie({ locale: 'en' });
      }
    }
  });
}

export function useCompanionSession({
  selectedExtId,
  setSelectedExtId,
  selectedEntryRef,
  activeTabIdRef,
  draggingUntilRef,
  refreshTabRef,
  onApplyRevisionedState,
  onUnauthorizedReset,
}: UseCompanionSessionOpts) {
  const [auth, setAuth] = useState<CompanionAuthState>('loading');
  const [pairErr, setPairErr] = useState('');
  const [sseErr, setSseErr] = useState('');
  const [instances, setInstances] = useState<CompanionPublicInstance[]>([]);
  const [selectedId, setSelectedId] = useState('');
  const [offlineReading, setOfflineReading] = useState(false);
  const [mpvState, setMpvState] = useState<MpvWindowState | null>(null);

  const selectedIdRef = useRef('');
  selectedIdRef.current = selectedId;
  const activeExtIdRef = useRef('');
  const authRef = useRef<CompanionAuthState>(auth);
  authRef.current = auth;
  const esRef = useRef<EventSource | null>(null);
  const sseFailCountRef = useRef(0);
  const serverShutdownRef = useRef(false);
  const hiddenAtRef = useRef(0);
  const lastConnectAttemptRef = useRef(0);
  const applyStateRef = useRef(onApplyRevisionedState);
  applyStateRef.current = onApplyRevisionedState;
  const unauthResetRef = useRef(onUnauthorizedReset);
  unauthResetRef.current = onUnauthorizedReset;

  const activeInstance = useMemo(
    () => instances.find((i) => i.instanceId === selectedId) || null,
    [instances, selectedId],
  );
  const instanceExts = activeInstance?.extensions || [];
  const activeExt = useMemo(
    () => instanceExts.find((e) => e.pluginId === selectedExtId) || instanceExts[0] || null,
    [instanceExts, selectedExtId],
  );
  activeExtIdRef.current = activeExt?.pluginId || '';

  const extBase =
    activeInstance && activeExt
      ? `/api/companion/instances/${encodeURIComponent(activeInstance.instanceId)}/ext/${activeExt.pluginId}`
      : '';

  const closeSSE = useCallback(() => {
    if (esRef.current) {
      esRef.current.close();
      esRef.current = null;
    }
  }, []);

  const connectSSE = useCallback(() => {
    closeSSE();
    sseFailCountRef.current = 0;
    serverShutdownRef.current = false;
    lastConnectAttemptRef.current = Date.now();
    setSseErr('');
    esRef.current = createCompanionEventSource(
      {
        selectedIdRef,
        activeExtIdRef,
        selectedEntryRef,
        activeTabIdRef,
        draggingUntilRef,
        refreshTabRef,
        applyStateRef,
        sseFailCountRef,
        serverShutdownRef,
      },
      { closeSSE, setSseErr, setInstances, setOfflineReading, setSelectedId },
    );
  }, [activeTabIdRef, closeSSE, draggingUntilRef, refreshTabRef, selectedEntryRef]);

  useEffect(() => {
    const unsubLocale = bindCompanionLocaleCookieSync();
    const resumeSSEIfNeeded = (force = false) => {
      if (authRef.current !== 'ready' || serverShutdownRef.current) return;
      const es = esRef.current;
      if (
        !force &&
        es &&
        es.readyState === EventSource.CONNECTING &&
        Date.now() - lastConnectAttemptRef.current < 2000
      ) {
        return;
      }
      if (force || !es || es.readyState !== EventSource.OPEN) connectSSE();
    };
    const onPageHide = () => closeSSE();
    const onPageShow = (ev: PageTransitionEvent) => resumeSSEIfNeeded(Boolean(ev.persisted));
    const onVisibilityChange = () => {
      if (document.visibilityState === 'hidden') {
        hiddenAtRef.current = Date.now();
        return;
      }
      if (document.visibilityState === 'visible') {
        const sleptLong = hiddenAtRef.current > 0 && Date.now() - hiddenAtRef.current > 15000;
        hiddenAtRef.current = 0;
        resumeSSEIfNeeded(sleptLong);
      }
    };

    window.addEventListener('pagehide', onPageHide);
    window.addEventListener('pageshow', onPageShow);
    document.addEventListener('visibilitychange', onVisibilityChange);
    setCompanionUnauthorizedHandler(() => {
      closeSSE();
      clearCompanionCsrf();
      setMpvState(null);
      setOfflineReading(false);
      unauthResetRef.current();
      setPairErr(translate('comp.sessionRevoked'));
      setAuth('pair');
    });

    (async () => {
      const r = await bootstrapCompanionSession();
      if (!r.ok) {
        if (r.error) setPairErr(formatPairError(r.error));
        setAuth('pair');
        return;
      }
      applyCompanionServerDefaults(r);
      setAuth('ready');
      try {
        const res = await compGet<{ instances: CompanionPublicInstance[] }>('/api/companion/instances');
        setInstances(res.instances || []);
        if (res.instances?.[0]) setSelectedId(res.instances[0].instanceId);
      } catch {
        /* wait for SSE */
      }
      connectSSE();
    })();
    return () => {
      unsubLocale();
      setThemePersistHandler(null);
      setCompanionUnauthorizedHandler(null);
      window.removeEventListener('pagehide', onPageHide);
      window.removeEventListener('pageshow', onPageShow);
      document.removeEventListener('visibilitychange', onVisibilityChange);
      onPageHide();
    };
  }, [closeSSE, connectSSE]);

  const activeExtPluginId = activeExt?.pluginId;
  useEffect(() => {
    if (activeExtPluginId && activeExtPluginId !== selectedExtId) {
      setSelectedExtId(activeExtPluginId);
    }
  }, [activeExtPluginId, selectedExtId, setSelectedExtId]);

  // Poll window mpv playback state (always directly from mpvSocket) + extension { revision, state }
  useEffect(() => {
    if (auth !== 'ready' || !selectedId || offlineReading) return;
    let alive = true;
    const refreshStates = async () => {
      try {
        const st = await compGet<MpvWindowState>(
          `/api/companion/instances/${encodeURIComponent(selectedId)}/state`,
        );
        if (alive) setMpvState(st);
      } catch {
        /* handled by 401 handler / SSE */
      }

      if (extBase && activeExt?.companionState && Date.now() >= draggingUntilRef.current) {
        try {
          const env = await compGet<CompanionStateEnvelope>(`${extBase}/ext/v1/companion/state`);
          if (alive && Date.now() >= draggingUntilRef.current && env && typeof env.state === 'object') {
            applyStateRef.current(env.revision, env.state, false);
          }
        } catch {
          /* extension may not be ready */
        }
      }
    };
    void refreshStates();
    const timer = window.setInterval(() => {
      if (!document.hidden) void refreshStates();
    }, 2500);
    return () => {
      alive = false;
      window.clearInterval(timer);
    };
  }, [auth, selectedId, extBase, activeExt?.companionState, offlineReading, draggingUntilRef]);

  const handlePaired = async (defaults: CompanionDefaults) => {
    applyCompanionServerDefaults(defaults);
    serverShutdownRef.current = false;
    setAuth('ready');
    const res = await compGet<{ instances: CompanionPublicInstance[] }>('/api/companion/instances');
    setInstances(res.instances || []);
    if (res.instances?.[0]) setSelectedId(res.instances[0].instanceId);
    connectSSE();
  };

  return {
    auth,
    pairErr,
    setPairErr,
    sseErr,
    instances,
    selectedId,
    setSelectedId,
    offlineReading,
    setOfflineReading,
    mpvState,
    setMpvState,
    activeInstance,
    instanceExts,
    activeExt,
    extBase,
    connectSSE,
    handlePaired,
  };
}

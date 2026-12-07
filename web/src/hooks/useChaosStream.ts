import { useCallback, useEffect, useRef, useState } from 'react';
import type {
  ConnectionState,
  LogEntry,
  RulesConfigResponse,
  StatsSnapshot,
  StreamPayload,
} from '../types';

const MAX_LOGS = 500;

const emptyStats: StatsSnapshot = {
  uptime_seconds: 0,
  total_requests: 0,
  passed_requests: 0,
  faulted_requests: 0,
  latency_faults: 0,
  total_added_latency_ms: 0,
  status_faults: 0,
  aborted_connections: 0,
  json_overrides: 0,
  client_canceled: 0,
  config_reloads: 0,
  config_reload_errors: 0,
  rules: {},
};

export function useChaosStream() {
  const [logs, setLogs] = useState<LogEntry[]>([]);
  const [stats, setStats] = useState<StatsSnapshot>(emptyStats);
  const [rulesConfig, setRulesConfig] = useState<RulesConfigResponse | null>(null);
  const [connection, setConnection] = useState<ConnectionState>('connecting');
  const [paused, setPaused] = useState(false);
  const [bufferedCount, setBufferedCount] = useState(0);
  const [reloadBanner, setReloadBanner] = useState<string | null>(null);

  const pausedRef = useRef(paused);
  const bufferRef = useRef<LogEntry[]>([]);
  const toastTimerRef = useRef<number | undefined>(undefined);

  const showToast = useCallback((msg: string) => {
    setReloadBanner(msg);
    if (toastTimerRef.current) {
      window.clearTimeout(toastTimerRef.current);
    }
    toastTimerRef.current = window.setTimeout(() => setReloadBanner(null), 3200);
  }, []);

  useEffect(() => {
    pausedRef.current = paused;
  }, [paused]);

  const fetchRules = useCallback(async () => {
    try {
      const res = await fetch('/__chaos/rules');
      if (res.ok) {
        const data = (await res.json()) as RulesConfigResponse;
        setRulesConfig(data);
      }
    } catch {
      // Ignore transient fetch errors while reconnecting
    }
  }, []);

  useEffect(() => {
    void fetchRules();
  }, [fetchRules]);

  useEffect(() => {
    let es: EventSource | null = null;
    let retryTimer: number | undefined;

    const connect = () => {
      setConnection('connecting');
      es = new EventSource('/__chaos/events');

      es.onopen = () => {
        setConnection('connected');
      };

      es.onmessage = (ev) => {
        try {
          const payload = JSON.parse(ev.data) as StreamPayload;
          if (payload.type === 'init') {
            const ordered = [...(payload.entries || [])].reverse();
            setLogs(ordered.slice(0, MAX_LOGS));
            setStats(payload.stats);
            bufferRef.current = [];
            setBufferedCount(0);
          } else if (payload.type === 'request' && payload.entry) {
            setStats(payload.stats);
            if (pausedRef.current) {
              bufferRef.current = [payload.entry, ...bufferRef.current].slice(0, MAX_LOGS);
              setBufferedCount(bufferRef.current.length);
            } else {
              setLogs((prev) => [payload.entry, ...prev].slice(0, MAX_LOGS));
            }
          } else if (payload.type === 'reload') {
            setStats(payload.stats);
            void fetchRules();
          } else if (payload.type === 'clear') {
            setStats(payload.stats);
            bufferRef.current = [];
            setBufferedCount(0);
            setLogs([]);
          }
        } catch {
          // Ignore malformed frame
        }
      };

      es.onerror = () => {
        setConnection('disconnected');
        es?.close();
        retryTimer = window.setTimeout(connect, 2000);
      };
    };

    connect();

    return () => {
      if (retryTimer) {
        window.clearTimeout(retryTimer);
      }
      es?.close();
    };
  }, [fetchRules]);

  const togglePause = useCallback(() => {
    setPaused((prev) => {
      const next = !prev;
      if (!next && bufferRef.current.length > 0) {
        const pending = bufferRef.current;
        bufferRef.current = [];
        setBufferedCount(0);
        setLogs((existing) => [...pending, ...existing].slice(0, MAX_LOGS));
      }
      return next;
    });
  }, []);

  const clearLogs = useCallback(async () => {
    bufferRef.current = [];
    setBufferedCount(0);
    setLogs([]);
    try {
      await fetch('/__chaos/logs', { method: 'POST' });
    } catch {
      // Local state already cleared
    }
  }, []);

  const sendControl = useCallback(
    async (body: Record<string, unknown>, successMsg?: string): Promise<string | null> => {
      try {
        const res = await fetch('/__chaos/control', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
        });
        const data = (await res.json()) as { error?: string };
        if (!res.ok) {
          return data.error ?? 'Action failed';
        }
        await fetchRules();
        if (successMsg) {
          showToast(successMsg);
        }
        return null;
      } catch {
        return 'Failed to reach Chaos Proxy server';
      }
    },
    [fetchRules, showToast]
  );

  return {
    logs,
    stats,
    rulesConfig,
    connection,
    paused,
    bufferedCount,
    reloadBanner,
    showToast,
    togglePause,
    clearLogs,
    sendControl,
  };
}

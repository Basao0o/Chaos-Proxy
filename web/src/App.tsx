import { useMemo, useState } from 'react';
import { EventDrawer } from './components/EventDrawer';
import { RulesPanel } from './components/RulesPanel';
import { TrafficSimulator } from './components/TrafficSimulator';
import { UpstreamSwitcher } from './components/UpstreamSwitcher';
import { YamlEditorPanel } from './components/YamlEditorPanel';
import { useChaosStream } from './hooks/useChaosStream';
import type { LogEntry, OutcomeFilter, QuickRuleDraft } from './types';

const METHODS = ['ALL', 'GET', 'POST', 'PUT', 'PATCH', 'DELETE'];

function formatTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleTimeString('en-GB', {
    hour12: false,
    fractionalSecondDigits: 3,
  });
}

function formatStatusCell(e: LogEntry): { text: string; cls: string } {
  if (e.aborted) {
    return {
      text: e.abort_mode === 'mid_stream' ? '--- CUT' : '--- RST',
      cls: 'status-drop',
    };
  }
  if (e.canceled && e.status_code === 0) {
    return { text: '499 CANC', cls: 'status-warn' };
  }
  const code = e.status_code || 200;
  if (code >= 500) return { text: `${code} ERR`, cls: 'status-err' };
  if (code === 429) return { text: `429 RATE`, cls: 'status-warn' };
  if (code >= 400) return { text: `${code} WARN`, cls: 'status-warn' };
  return { text: `${code} OK`, cls: 'status-ok' };
}

export function App() {
  const {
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
  } = useChaosStream();

  const [outcomeFilter, setOutcomeFilter] = useState<OutcomeFilter>('all');
  const [methodFilter, setMethodFilter] = useState<string>('ALL');
  const [ruleFilter, setRuleFilter] = useState<string | null>(null);
  const [search, setSearch] = useState<string>('');
  const [selectedId, setSelectedId] = useState<number | null>(null);
  const [showRules, setShowRules] = useState<boolean>(false);
  const [showYaml, setShowYaml] = useState<boolean>(false);
  const [copiedEnv, setCopiedEnv] = useState<string | null>(null);

  const chaosPaused = rulesConfig?.paused ?? false;
  const activePreset = rulesConfig?.preset ?? 'default';

  const proxyBaseUrl = useMemo(() => {
    const listen = rulesConfig?.listen ?? ':8080';
    if (listen.startsWith(':')) return `http://localhost${listen}`;
    if (listen.startsWith('http')) return listen;
    return `http://${listen}`;
  }, [rulesConfig?.listen]);

  const filteredLogs = useMemo(() => {
    const q = search.trim().toLowerCase();
    return logs.filter((entry) => {
      if (outcomeFilter === 'fault' && !entry.triggered) return false;
      if (outcomeFilter === 'pass' && entry.triggered) return false;
      if (outcomeFilter === 'drop' && !entry.aborted) return false;
      if (outcomeFilter === 'json' && !entry.json_mutated) return false;
      if (outcomeFilter === 'status' && !entry.status_fault) return false;

      if (methodFilter !== 'ALL' && entry.method.toUpperCase() !== methodFilter) {
        return false;
      }
      if (ruleFilter && entry.rule_name !== ruleFilter) {
        return false;
      }
      if (q) {
        const hay = `${entry.method} ${entry.path} ${entry.query ?? ''} ${entry.rule_name ?? ''} ${entry.status_code} ${entry.abort_mode ?? ''} ${entry.json_mode ?? ''}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [logs, outcomeFilter, methodFilter, ruleFilter, search]);

  const selectedEntry = useMemo(
    () => (selectedId !== null ? logs.find((l) => l.id === selectedId) ?? null : null),
    [logs, selectedId]
  );

  const chaosRate =
    stats.total_requests > 0
      ? Math.round((stats.faulted_requests / stats.total_requests) * 100)
      : 0;

  const handleCreateRule = async (draft: QuickRuleDraft) =>
    sendControl(
      { action: 'create_rule', rule: draft },
      `✔ Created fault rule for ${draft.method} ${draft.path}`
    );

  const copyEnvSnippet = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedEnv(text);
      showToast(`✔ Copied: ${text}`);
      window.setTimeout(() => setCopiedEnv(null), 1800);
    } catch {
      // Ignore
    }
  };

  return (
    <div className="app-shell">
      {/* Top Navigation & Quick Switchers */}
      <header className="topbar">
        <div className="brand">
          <div className="brand-logo">⚡</div>
          <div>
            <div className="brand-title">
              CHAOS PROXY <span className="brand-ver">DESKTOP</span>
            </div>
            <UpstreamSwitcher
              listen={rulesConfig?.listen ?? 'localhost:8080'}
              currentTarget={rulesConfig?.target ?? 'https://jsonplaceholder.typicode.com'}
              onSwitchTarget={(nextUrl) =>
                sendControl(
                  { action: 'set_target', target: nextUrl },
                  `✔ Upstream switched to ${nextUrl}`
                )
              }
            />
          </div>
        </div>

        <div className="topbar-actions">
          {/* Master Global Chaos Switch */}
          <button
            type="button"
            className={`btn ${chaosPaused ? 'btn-warn' : 'btn-master-on'}`}
            onClick={() =>
              void sendControl(
                { action: 'set_paused', paused: !chaosPaused },
                !chaosPaused
                  ? '⏸ Chaos injection paused (Clean pass-through mode)'
                  : '⚡ Chaos injection resumed'
              )
            }
            title="Toggle all fault injection globally in 1 click"
          >
            {chaosPaused ? '⏸ Chaos PAUSED' : '⚡ Chaos ACTIVE'}
          </button>

          <div className={`conn-pill conn-${paused ? 'paused' : connection}`}>
            <span className="conn-dot" />
            {paused
              ? `Tail Paused${bufferedCount > 0 ? ` (+${bufferedCount})` : ''}`
              : connection === 'connected'
                ? 'Live'
                : 'Connecting...'}
          </div>

          <button
            type="button"
            className={`btn ${showRules ? 'btn-active' : 'btn-outline'}`}
            onClick={() => {
              setShowRules((v) => !v);
              setShowYaml(false);
              if (!showRules) setSelectedId(null);
            }}
          >
            Rules ({rulesConfig?.rules.filter((r) => !r.disabled).length ?? 0}/
            {rulesConfig?.rules.length ?? 0})
          </button>

          <button
            type="button"
            className={`btn ${showYaml ? 'btn-active' : 'btn-outline'}`}
            onClick={() => {
              setShowYaml((v) => !v);
              setShowRules(false);
              if (!showYaml) setSelectedId(null);
            }}
          >
            YAML
          </button>
        </div>
      </header>

      {reloadBanner && <div className="reload-toast">{reloadBanner}</div>}

      {/* Network Profiles & Traffic Simulator Bar */}
      <TrafficSimulator
        activePreset={activePreset}
        onApplyPreset={async (preset, label) => {
          await sendControl(
            { action: 'apply_preset', preset },
            `✔ Activated network profile: ${label}`
          );
        }}
      />

      {/* KPI Telemetry Cards */}
      <section className="kpi-grid">
        <div className="kpi-card">
          <span className="kpi-label">Total Requests</span>
          <div className="kpi-value mono">{stats.total_requests}</div>
          <span className="kpi-foot">
            Passed: <strong className="text-ok">{stats.passed_requests}</strong> · Uptime:{' '}
            {Math.floor(stats.uptime_seconds)}s
          </span>
        </div>

        <div className="kpi-card">
          <span className="kpi-label">Faults Injected</span>
          <div className="kpi-row">
            <span className="kpi-value mono text-accent">{stats.faulted_requests}</span>
            <span className="kpi-badge mono">{chaosRate}% of traffic</span>
          </div>
          <div className="mini-bar">
            <div className="mini-bar-fill" style={{ width: `${chaosRate}%` }} />
          </div>
        </div>

        <div className="kpi-card">
          <span className="kpi-label">Injected Latency</span>
          <div className="kpi-value mono text-warn">+{stats.total_added_latency_ms} ms</div>
          <span className="kpi-foot">
            Delayed requests: <strong>{stats.latency_faults}</strong>
          </span>
        </div>

        <div className="kpi-card">
          <span className="kpi-label">Fault Breakdown</span>
          <div className="kpi-breakdown mono">
            <span className="bd-item">
              <i className="bd-dot bd-err" /> HTTP: <strong>{stats.status_faults}</strong>
            </span>
            <span className="bd-item">
              <i className="bd-dot bd-drop" /> TCP: <strong>{stats.aborted_connections}</strong>
            </span>
            <span className="bd-item">
              <i className="bd-dot bd-json" /> JSON: <strong>{stats.json_overrides}</strong>
            </span>
          </div>
          <span className="kpi-foot">
            Config reloads: <strong>{stats.config_reloads}</strong>
          </span>
        </div>
      </section>

      {/* Filter & Stream Controls Toolbar */}
      <section className="toolbar">
        <div className="search-wrap">
          <span className="search-icon">⌕</span>
          <input
            type="text"
            className="search-input"
            placeholder="Filter logs: /todos, slow-users, 429, tcp_rst..."
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          {search && (
            <button
              type="button"
              className="search-clear"
              onClick={() => setSearch('')}
              aria-label="Clear search"
            >
              ✕
            </button>
          )}
        </div>

        <div className="filter-pills">
          {(
            [
              ['all', 'All'],
              ['fault', 'Faults'],
              ['pass', 'Passed'],
              ['drop', 'TCP Drops'],
              ['status', '4xx / 5xx'],
              ['json', 'JSON'],
            ] as [OutcomeFilter, string][]
          ).map(([key, label]) => (
            <button
              key={key}
              type="button"
              className={`pill ${outcomeFilter === key ? 'pill-active' : ''}`}
              onClick={() => setOutcomeFilter(key)}
            >
              {label}
            </button>
          ))}
        </div>

        <div className="method-pills">
          {METHODS.map((m) => (
            <button
              key={m}
              type="button"
              className={`pill pill-sm mono ${methodFilter === m ? 'pill-active' : ''}`}
              onClick={() => setMethodFilter(m)}
            >
              {m}
            </button>
          ))}
        </div>

        <div className="stream-controls">
          {ruleFilter && (
            <button
              type="button"
              className="rule-filter-tag mono"
              onClick={() => setRuleFilter(null)}
              title="Clear rule filter"
            >
              ▸ {ruleFilter} ✕
            </button>
          )}

          <button
            type="button"
            className={`btn ${paused ? 'btn-warn' : 'btn-outline'}`}
            onClick={togglePause}
          >
            {paused
              ? `▶ Resume${bufferedCount > 0 ? ` (${bufferedCount})` : ''}`
              : '⏸ Pause Tail'}
          </button>

          <button
            type="button"
            className="btn btn-outline"
            onClick={() => {
              setSelectedId(null);
              void clearLogs();
            }}
          >
            Clear
          </button>
        </div>
      </section>

      {/* Main Content: Live Log Table + Side Panels */}
      <main className="workspace">
        <div className="table-container">
          <table className="log-table">
            <thead>
              <tr>
                <th style={{ width: '112px' }}>TIME</th>
                <th style={{ width: '92px' }}>STATE</th>
                <th style={{ width: '78px' }}>METHOD</th>
                <th>ENDPOINT</th>
                <th style={{ width: '104px' }}>STATUS</th>
                <th style={{ width: '125px', textAlign: 'right' }}>LATENCY</th>
                <th style={{ width: '28%' }}>RULE &amp; INJECTED FAULTS</th>
              </tr>
            </thead>
            <tbody>
              {filteredLogs.length === 0 ? (
                <tr>
                  <td colSpan={7} className="empty-cell">
                    <div className="empty-state">
                      <div className="empty-icon">⚡</div>
                      <h4>Ready to Intercept Traffic</h4>
                      <p>
                        Click <strong>&ldquo;Traffic Burst (8 reqs)&rdquo;</strong> above for an
                        instant demo, or point your local project to the proxy via <code>.env</code>:
                      </p>

                      <div className="env-snippets">
                        {[
                          `VITE_API_URL=${proxyBaseUrl}`,
                          `NEXT_PUBLIC_API_URL=${proxyBaseUrl}`,
                        ].map((snippet) => (
                          <button
                            key={snippet}
                            type="button"
                            className="env-chip mono"
                            onClick={() => void copyEnvSnippet(snippet)}
                            title="Click to copy for your .env file"
                          >
                            <span>{snippet}</span>
                            <span className="env-copy-lbl">
                              {copiedEnv === snippet ? '✔' : 'Copy'}
                            </span>
                          </button>
                        ))}
                      </div>
                    </div>
                  </td>
                </tr>
              ) : (
                filteredLogs.map((entry) => {
                  const st = formatStatusCell(entry);
                  const isSelected = selectedEntry?.id === entry.id;
                  const fullPath = entry.query ? `${entry.path}?${entry.query}` : entry.path;
                  const durWidth = Math.min(100, Math.round((entry.duration_ms / 1600) * 100));

                  return (
                    <tr
                      key={entry.id}
                      className={`log-row ${entry.aborted ? 'row-drop' : entry.triggered ? 'row-fault' : ''} ${isSelected ? 'row-selected' : ''}`}
                      onClick={() => {
                        setShowRules(false);
                        setShowYaml(false);
                        setSelectedId((prev) => (prev === entry.id ? null : entry.id));
                      }}
                    >
                      <td className="mono text-muted">{formatTime(entry.timestamp)}</td>
                      <td>
                        {entry.aborted ? (
                          <span className="badge badge-drop">DROP</span>
                        ) : entry.triggered ? (
                          <span className="badge badge-fault">FAULT</span>
                        ) : (
                          <span className="badge badge-pass">PASS</span>
                        )}
                      </td>
                      <td>
                        <span className={`method-tag method-${entry.method.toLowerCase()}`}>
                          {entry.method}
                        </span>
                      </td>
                      <td className="path-cell mono" title={fullPath}>
                        {entry.path}
                        {entry.query && <span className="query-part">?{entry.query}</span>}
                      </td>
                      <td>
                        <span className={`status-pill mono ${st.cls}`}>{st.text}</span>
                      </td>
                      <td className="latency-cell mono">
                        <div className="lat-wrap">
                          <span
                            className={
                              entry.duration_ms >= 1000
                                ? 'text-danger'
                                : entry.duration_ms >= 300
                                  ? 'text-warn'
                                  : 'text-muted'
                            }
                          >
                            {Math.round(entry.duration_ms)} ms
                          </span>
                          <div className="lat-bar-bg">
                            <div
                              className={`lat-bar-fill ${entry.added_latency_ms > 0 ? 'lat-chaos' : ''}`}
                              style={{ width: `${Math.max(4, durWidth)}%` }}
                            />
                          </div>
                        </div>
                      </td>
                      <td>
                        {entry.triggered ? (
                          <div className="fault-tags">
                            {entry.rule_name && (
                              <span className="rule-pill mono">▸ {entry.rule_name}</span>
                            )}
                            {entry.added_latency_ms > 0 && (
                              <span className="tag tag-warn mono">
                                +{entry.added_latency_ms}ms
                              </span>
                            )}
                            {entry.status_fault && (
                              <span className="tag tag-err mono">status:{entry.status_code}</span>
                            )}
                            {entry.aborted && (
                              <span className="tag tag-err mono">abort:{entry.abort_mode}</span>
                            )}
                            {entry.json_mutated && (
                              <span className="tag tag-json mono">json:{entry.json_mode}</span>
                            )}
                          </div>
                        ) : entry.rule_matched ? (
                          <span className="skipped-rule mono">○ {entry.rule_name} (skip)</span>
                        ) : (
                          <span className="text-dim mono">—</span>
                        )}
                      </td>
                    </tr>
                  );
                })
              )}
            </tbody>
          </table>
        </div>

        {selectedEntry && (
          <EventDrawer
            entry={selectedEntry}
            onCreateRule={handleCreateRule}
            onClose={() => setSelectedId(null)}
          />
        )}

        {!selectedEntry && showRules && (
          <RulesPanel
            config={rulesConfig}
            stats={stats}
            activeRuleFilter={ruleFilter}
            onSelectRule={(r) => setRuleFilter(r)}
            onToggleRule={async (name, disabled) => {
              await sendControl(
                { action: 'toggle_rule', name, disabled },
                disabled ? `⏸ Rule ${name} disabled` : `⚡ Rule ${name} enabled`
              );
            }}
            onChangeProbability={async (name, probability) => {
              await sendControl({ action: 'set_probability', name, probability });
            }}
            onDeleteRule={async (name) => {
              await sendControl({ action: 'delete_rule', name }, `🗑 Rule ${name} deleted`);
            }}
            onCreateRule={handleCreateRule}
            onClose={() => setShowRules(false)}
          />
        )}

        {!selectedEntry && showYaml && (
          <YamlEditorPanel onClose={() => setShowYaml(false)} />
        )}
      </main>
    </div>
  );
}

import { useState } from 'react';
import type { LogEntry, QuickRuleDraft } from '../types';
import { QuickRuleForm } from './QuickRuleForm';

interface EventDrawerProps {
  entry: LogEntry;
  onCreateRule: (draft: QuickRuleDraft) => Promise<string | null>;
  onClose: () => void;
}

function formatBodyPreview(raw?: string): string {
  if (!raw) return '';
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

export function EventDrawer({ entry, onCreateRule, onClose }: EventDrawerProps) {
  const [copied, setCopied] = useState(false);
  const [replaying, setReplaying] = useState(false);
  const [replayed, setReplayed] = useState(false);
  const [showBuilder, setShowBuilder] = useState(false);
  const [previewTab, setPreviewTab] = useState<'final' | 'original'>('final');

  const fullPath = entry.query ? `${entry.path}?${entry.query}` : entry.path;
  const origin = window.location.origin;
  const curlCmd = `curl -i -X ${entry.method} "${origin}${fullPath}"`;

  const copyCurl = async () => {
    try {
      await navigator.clipboard.writeText(curlCmd);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // Clipboard unavailable
    }
  };

  const replayRequest = async () => {
    if (replaying) return;
    setReplaying(true);
    try {
      const headers: Record<string, string> = {};
      if (entry.request_headers) {
        for (const [k, v] of Object.entries(entry.request_headers)) {
          if (v !== '[REDACTED]' && k.toLowerCase() !== 'user-agent') {
            headers[k] = v;
          }
        }
      }
      const res = await fetch(fullPath, {
        method: entry.method,
        headers,
        cache: 'no-store',
      });
      await res.text();
    } catch {
      // Expected on TCP drop faults
    } finally {
      setReplaying(false);
      setReplayed(true);
      window.setTimeout(() => setReplayed(false), 1500);
    }
  };

  const upstreamMs = Math.max(0, entry.duration_ms - entry.added_latency_ms);
  const chaosPct =
    entry.duration_ms > 0
      ? Math.min(100, Math.round((entry.added_latency_ms / entry.duration_ms) * 100))
      : 0;

  const hasDiff = Boolean(entry.original_preview && entry.response_preview);
  const displayedBody =
    previewTab === 'original' && entry.original_preview
      ? formatBodyPreview(entry.original_preview)
      : formatBodyPreview(entry.response_preview);

  return (
    <aside className="side-panel side-panel-wide">
      <div className="panel-header">
        <div>
          <span className="panel-eyebrow">Event Inspector #{entry.id}</span>
          <h3 className="panel-title">
            <span className={`method-tag method-${entry.method.toLowerCase()}`}>
              {entry.method}
            </span>
            <code className="mono">{fullPath}</code>
          </h3>
        </div>
        <button type="button" className="icon-close" onClick={onClose} aria-label="Close">
          ✕
        </button>
      </div>

      <div className="panel-body">
        {/* Quick 1-Click Actions */}
        <div className="drawer-actions">
          <button
            type="button"
            className="btn btn-outline"
            style={{ flex: 1, justifyContent: 'center' }}
            disabled={replaying}
            onClick={() => void replayRequest()}
          >
            {replaying ? '↻ Sending...' : replayed ? '✔ Replayed!' : '↻ Replay Request'}
          </button>

          <button
            type="button"
            className={`btn ${showBuilder ? 'btn-active' : 'btn-primary'}`}
            style={{ flex: 1, justifyContent: 'center' }}
            onClick={() => setShowBuilder((v) => !v)}
          >
            ⚡ Break Endpoint
          </button>
        </div>

        {showBuilder && (
          <QuickRuleForm
            initialMethod={entry.method}
            initialPath={entry.path}
            onSubmit={onCreateRule}
            onCancel={() => setShowBuilder(false)}
          />
        )}

        <div className="detail-grid">
          <div className="detail-card">
            <span className="detail-label">Outcome</span>
            <span className="detail-val">
              {entry.aborted ? (
                <span className="badge badge-drop">
                  DROP ({entry.abort_mode === 'mid_stream' ? 'MID-STREAM' : 'TCP RST'})
                </span>
              ) : entry.triggered ? (
                <span className="badge badge-fault">FAULT · HTTP {entry.status_code}</span>
              ) : (
                <span className="badge badge-pass">PASS · HTTP {entry.status_code}</span>
              )}
            </span>
          </div>

          <div className="detail-card">
            <span className="detail-label">Total Duration</span>
            <span className="detail-val mono">{entry.duration_ms.toFixed(1)} ms</span>
          </div>

          <div className="detail-card">
            <span className="detail-label">Timestamp</span>
            <span className="detail-val mono">
              {new Date(entry.timestamp).toLocaleTimeString('en-GB', {
                hour12: false,
                fractionalSecondDigits: 3,
              })}
            </span>
          </div>

          <div className="detail-card">
            <span className="detail-label">Client</span>
            <span className="detail-val mono">{entry.remote_addr || '127.0.0.1'}</span>
          </div>
        </div>

        {/* Timing Bar */}
        <div className="panel-section">
          <div className="section-title">Latency Breakdown</div>
          <div className="timing-bar">
            <div
              className="timing-seg timing-chaos"
              style={{ width: `${chaosPct}%` }}
              title={`Injected Chaos Latency: ${entry.added_latency_ms} ms`}
            />
            <div
              className="timing-seg timing-upstream"
              style={{ width: `${100 - chaosPct}%` }}
              title={`Real Network / Upstream Duration: ${upstreamMs.toFixed(1)} ms`}
            />
          </div>
          <div className="timing-legend">
            <span>
              <i className="legend-dot dot-chaos" /> Injected Chaos:{' '}
              <strong className="mono">+{entry.added_latency_ms} ms</strong>
            </span>
            <span>
              <i className="legend-dot dot-upstream" /> Upstream:{' '}
              <strong className="mono">{upstreamMs.toFixed(1)} ms</strong>
            </span>
          </div>
        </div>

        {/* Response Body Preview (Before & After JSON Mutation) */}
        {displayedBody && (
          <div className="panel-section">
            <div className="section-header-inline">
              <span className="section-title">
                {hasDiff ? 'JSON Payload (Mutation Diff)' : 'Response Body Preview'}
              </span>
              {hasDiff && (
                <div className="qf-tabs">
                  <button
                    type="button"
                    className={`pill pill-sm ${previewTab === 'final' ? 'pill-active' : ''}`}
                    onClick={() => setPreviewTab('final')}
                  >
                    Mutated
                  </button>
                  <button
                    type="button"
                    className={`pill pill-sm ${previewTab === 'original' ? 'pill-active' : ''}`}
                    onClick={() => setPreviewTab('original')}
                  >
                    Upstream Raw
                  </button>
                </div>
              )}
            </div>
            <pre className="body-preview mono">{displayedBody}</pre>
          </div>
        )}

        {/* Chaos Trace */}
        <div className="panel-section">
          <div className="section-title">Chaos Engine Trace</div>
          <div className="trace-list">
            <div className="trace-row">
              <span>Matched Rule</span>
              <strong className="mono">
                {entry.rule_matched ? entry.rule_name : '— (no match)'}
              </strong>
            </div>
            <div className="trace-row">
              <span>Fault Triggered</span>
              <strong>{entry.triggered ? 'Yes (Fault Injected)' : 'No (Clean Pass)'}</strong>
            </div>
            {entry.status_fault && (
              <div className="trace-row">
                <span>HTTP Status Fault</span>
                <strong className="mono text-danger">Synthetic {entry.status_code}</strong>
              </div>
            )}
            {entry.aborted && (
              <div className="trace-row">
                <span>Socket Abort</span>
                <strong className="mono text-danger">http.Hijacker ({entry.abort_mode})</strong>
              </div>
            )}
            {entry.json_mutated && (
              <div className="trace-row">
                <span>JSON Override</span>
                <strong className="mono text-accent">json_override ({entry.json_mode})</strong>
              </div>
            )}
            {entry.canceled && (
              <div className="trace-row">
                <span>Client Canceled</span>
                <strong className="text-warn">Context Canceled (Timeout)</strong>
              </div>
            )}
          </div>
        </div>

        <div className="panel-section">
          <div className="section-header-inline">
            <span className="section-title">cURL Command</span>
            <button type="button" className="btn btn-ghost btn-xs" onClick={() => void copyCurl()}>
              {copied ? '✔ Copied' : 'Copy'}
            </button>
          </div>
          <pre className="curl-box mono">{curlCmd}</pre>
        </div>
      </div>
    </aside>
  );
}

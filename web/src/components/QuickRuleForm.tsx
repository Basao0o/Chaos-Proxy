import { useState } from 'react';
import type { QuickRuleDraft } from '../types';

interface QuickRuleFormProps {
  initialMethod?: string;
  initialPath?: string;
  onSubmit: (draft: QuickRuleDraft) => Promise<string | null>;
  onCancel: () => void;
}

export function QuickRuleForm({
  initialMethod = 'GET',
  initialPath = '/api/example',
  onSubmit,
  onCancel,
}: QuickRuleFormProps) {
  const [method, setMethod] = useState(initialMethod.toUpperCase());
  const [pathMode, setPathMode] = useState<'exact' | 'prefix'>('exact');
  const [path, setPath] = useState(initialPath);
  const [probPct, setProbPct] = useState(100);
  const [faultType, setFaultType] = useState<QuickRuleDraft['fault_type']>('status');
  const [statusCode, setStatusCode] = useState(503);
  const [delayMs, setDelayMs] = useState(1200);
  const [jitterMs, setJitterMs] = useState(300);
  const [abortMode, setAbortMode] = useState<'tcp_rst' | 'mid_stream'>('tcp_rst');
  const [jsonPatch, setJsonPatch] = useState('{"chaos_injected": true}');
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr(null);

    const resErr = await onSubmit({
      method,
      path_mode: pathMode,
      path,
      probability: probPct / 100,
      fault_type: faultType,
      delay_ms: faultType === 'latency' ? delayMs : 0,
      jitter_ms: faultType === 'latency' ? jitterMs : 0,
      status_code: statusCode,
      abort_mode: abortMode,
      json_patch: jsonPatch,
    });

    setBusy(false);
    if (resErr) {
      setErr(resErr);
    } else {
      onCancel();
    }
  };

  return (
    <form className="quick-form" onSubmit={(e) => void handleCreate(e)}>
      <div className="quick-form-title">⚡ Visual Rule Builder (No YAML Required)</div>
      {err && <div className="yaml-alert yaml-alert-err mono">{err}</div>}

      <div className="qf-row">
        <select
          className="qf-select mono"
          value={method}
          onChange={(e) => setMethod(e.target.value)}
        >
          <option value="ANY">ANY</option>
          <option value="GET">GET</option>
          <option value="POST">POST</option>
          <option value="PUT">PUT</option>
          <option value="PATCH">PATCH</option>
          <option value="DELETE">DELETE</option>
        </select>

        <select
          className="qf-select"
          value={pathMode}
          onChange={(e) => setPathMode(e.target.value as 'exact' | 'prefix')}
        >
          <option value="exact">Exact Path</option>
          <option value="prefix">Prefix /*</option>
        </select>
      </div>

      <input
        type="text"
        className="qf-input mono"
        value={path}
        onChange={(e) => setPath(e.target.value)}
        placeholder="/users/1"
        required
      />

      <div className="qf-field">
        <span className="qf-label">Fault to Inject:</span>
        <div className="qf-tabs">
          {(
            [
              ['status', 'HTTP Error'],
              ['latency', 'Latency'],
              ['abort', 'TCP Drop'],
              ['json_patch', 'JSON Patch'],
            ] as [QuickRuleDraft['fault_type'], string][]
          ).map(([k, label]) => (
            <button
              key={k}
              type="button"
              className={`pill pill-sm ${faultType === k ? 'pill-active' : ''}`}
              onClick={() => setFaultType(k)}
            >
              {label}
            </button>
          ))}
        </div>
      </div>

      {faultType === 'status' && (
        <div className="qf-row">
          <select
            className="qf-select mono"
            style={{ flex: 1 }}
            value={statusCode}
            onChange={(e) => setStatusCode(Number(e.target.value))}
          >
            <option value={500}>500 Internal Server Error</option>
            <option value={502}>502 Bad Gateway</option>
            <option value={503}>503 Service Unavailable</option>
            <option value={429}>429 Too Many Requests (+Retry-After)</option>
            <option value={401}>401 Unauthorized</option>
            <option value={404}>404 Not Found</option>
          </select>
        </div>
      )}

      {faultType === 'latency' && (
        <div className="qf-row">
          <label className="qf-inline-lbl">
            Delay (ms)
            <input
              type="number"
              className="qf-input mono"
              min={10}
              max={60000}
              value={delayMs}
              onChange={(e) => setDelayMs(Number(e.target.value))}
            />
          </label>
          <label className="qf-inline-lbl">
            Jitter ± (ms)
            <input
              type="number"
              className="qf-input mono"
              min={0}
              max={30000}
              value={jitterMs}
              onChange={(e) => setJitterMs(Number(e.target.value))}
            />
          </label>
        </div>
      )}

      {faultType === 'abort' && (
        <select
          className="qf-select mono"
          value={abortMode}
          onChange={(e) => setAbortMode(e.target.value as 'tcp_rst' | 'mid_stream')}
        >
          <option value="tcp_rst">TCP RST (Immediate ECONNRESET)</option>
          <option value="mid_stream">Mid-Stream Cut (Truncated JSON Body)</option>
        </select>
      )}

      {faultType === 'json_patch' && (
        <input
          type="text"
          className="qf-input mono"
          value={jsonPatch}
          onChange={(e) => setJsonPatch(e.target.value)}
          placeholder='{"completed": true, "error": "corrupted"}'
        />
      )}

      <div className="qf-field">
        <div className="qf-slider-head">
          <span className="qf-label">Trigger Probability:</span>
          <strong className="mono text-accent">{probPct}%</strong>
        </div>
        <input
          type="range"
          min={5}
          max={100}
          step={5}
          value={probPct}
          onChange={(e) => setProbPct(Number(e.target.value))}
          className="prob-slider"
        />
      </div>

      <div className="qf-actions">
        <button type="button" className="btn btn-ghost" onClick={onCancel}>
          Cancel
        </button>
        <button type="submit" className="btn btn-primary" disabled={busy}>
          {busy ? 'Creating...' : 'Activate Rule'}
        </button>
      </div>
    </form>
  );
}

import { useEffect, useState } from 'react';

const STORAGE_KEY = 'chaos_proxy_recent_targets';

const DEFAULT_TARGETS = [
  'https://jsonplaceholder.typicode.com',
  'http://localhost:3000',
  'http://localhost:8000',
  'http://localhost:5000',
  'https://httpbin.org',
];

interface UpstreamSwitcherProps {
  listen: string;
  currentTarget: string;
  onSwitchTarget: (nextTarget: string) => Promise<string | null>;
}

export function UpstreamSwitcher({
  listen,
  currentTarget,
  onSwitchTarget,
}: UpstreamSwitcherProps) {
  const [open, setOpen] = useState(false);
  const [customUrl, setCustomUrl] = useState(currentTarget);
  const [recent, setRecent] = useState<string[]>(DEFAULT_TARGETS);
  const [err, setErr] = useState<string | null>(null);

  useEffect(() => {
    setCustomUrl(currentTarget);
  }, [currentTarget]);

  useEffect(() => {
    try {
      const saved = localStorage.getItem(STORAGE_KEY);
      if (saved) {
        const parsed = JSON.parse(saved) as string[];
        if (Array.isArray(parsed) && parsed.length > 0) {
          setRecent(Array.from(new Set([...parsed, ...DEFAULT_TARGETS])).slice(0, 7));
        }
      }
    } catch {
      // Ignore storage error
    }
  }, []);

  const applyTarget = async (url: string) => {
    setErr(null);
    const resErr = await onSwitchTarget(url);
    if (resErr) {
      setErr(resErr);
      return;
    }
    const updated = Array.from(new Set([url, ...recent])).slice(0, 7);
    setRecent(updated);
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(updated));
    } catch {
      // Ignore
    }
    setOpen(false);
  };

  return (
    <div className="target-switcher">
      <button
        type="button"
        className="target-trigger mono"
        onClick={() => setOpen((v) => !v)}
        title="Click to switch the upstream target API"
      >
        <span className="text-muted">{listen}</span>
        <span className="text-dim">→</span>
        <strong>{currentTarget}</strong>
        <span className="caret">▾</span>
      </button>

      {open && (
        <div className="target-popover">
          <div className="popover-head">
            <span>Target Upstream API</span>
            <button type="button" className="icon-close" onClick={() => setOpen(false)}>
              ✕
            </button>
          </div>

          {err && <div className="yaml-alert yaml-alert-err mono">{err}</div>}

          <form
            className="target-form"
            onSubmit={(e) => {
              e.preventDefault();
              void applyTarget(customUrl);
            }}
          >
            <input
              type="url"
              className="qf-input mono"
              value={customUrl}
              onChange={(e) => setCustomUrl(e.target.value)}
              placeholder="http://localhost:3000"
              required
            />
            <button type="submit" className="btn btn-primary btn-xs">
              Apply
            </button>
          </form>

          <div className="target-list">
            {recent.map((u) => (
              <button
                key={u}
                type="button"
                className={`target-option mono ${u === currentTarget ? 'target-option-active' : ''}`}
                onClick={() => void applyTarget(u)}
              >
                <span>{u}</span>
                {u === currentTarget && <span className="text-ok">● active</span>}
              </button>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}

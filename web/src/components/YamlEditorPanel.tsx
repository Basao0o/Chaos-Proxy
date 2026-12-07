import { useEffect, useState } from 'react';

interface YamlEditorPanelProps {
  onClose: () => void;
}

export function YamlEditorPanel({ onClose }: YamlEditorPanelProps) {
  const [yamlText, setYamlText] = useState('');
  const [filePath, setFilePath] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [savedMsg, setSavedMsg] = useState<string | null>(null);

  useEffect(() => {
    let active = true;
    (async () => {
      try {
        const res = await fetch('/__chaos/yaml');
        if (res.ok && active) {
          const data = (await res.json()) as { path?: string; yaml?: string };
          setYamlText(data.yaml ?? '');
          setFilePath(data.path ?? 'in-memory');
        }
      } catch {
        if (active) setError('Failed to load YAML configuration');
      } finally {
        if (active) setLoading(false);
      }
    })();
    return () => {
      active = false;
    };
  }, []);

  const handleSave = async () => {
    setSaving(true);
    setError(null);
    setSavedMsg(null);
    try {
      const res = await fetch('/__chaos/yaml', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ yaml: yamlText }),
      });
      const data = (await res.json()) as { error?: string; rules?: number };
      if (!res.ok) {
        setError(data.error ?? 'YAML validation failed');
      } else {
        setSavedMsg(`✔ Applied (${data.rules ?? 0} active rules)`);
        window.setTimeout(() => setSavedMsg(null), 3000);
      }
    } catch {
      setError('Failed to connect to Chaos Proxy server');
    } finally {
      setSaving(false);
    }
  };

  return (
    <aside className="side-panel side-panel-wide">
      <div className="panel-header">
        <div>
          <span className="panel-eyebrow">Live YAML Configuration</span>
          <h3 className="panel-title">
            <code className="mono">{filePath || 'chaos.yaml'}</code>
          </h3>
        </div>
        <button type="button" className="icon-close" onClick={onClose} aria-label="Close">
          ✕
        </button>
      </div>

      <div className="panel-body yaml-editor-body">
        {error && <div className="yaml-alert yaml-alert-err mono">✖ {error}</div>}
        {savedMsg && <div className="yaml-alert yaml-alert-ok">{savedMsg}</div>}

        {loading ? (
          <div className="text-muted">Loading configuration...</div>
        ) : (
          <textarea
            className="yaml-textarea mono"
            spellCheck={false}
            value={yamlText}
            onChange={(e) => setYamlText(e.target.value)}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
                e.preventDefault();
                void handleSave();
              }
            }}
          />
        )}

        <div className="yaml-footer">
          <span className="text-muted" style={{ fontSize: '11.5px' }}>
            ⌘S / Ctrl+S to validate &amp; hot-apply
          </span>
          <button
            type="button"
            className="btn btn-primary"
            disabled={loading || saving}
            onClick={() => void handleSave()}
          >
            {saving ? 'Validating...' : 'Save & Apply'}
          </button>
        </div>
      </div>
    </aside>
  );
}

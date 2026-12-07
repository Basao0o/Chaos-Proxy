import { useState } from 'react';

interface SimPreset {
  label: string;
  method: string;
  url: string;
  headers?: Record<string, string>;
  body?: string;
}

const PRESETS: SimPreset[] = [
  { label: 'GET /comments (Pass)', method: 'GET', url: '/comments?postId=1' },
  { label: 'GET /users/1 (Latency)', method: 'GET', url: '/users/1' },
  { label: 'GET /todos/1 (JSON Patch)', method: 'GET', url: '/todos/1' },
  {
    label: 'POST /posts (429 Limit)',
    method: 'POST',
    url: '/posts',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ title: 'chaos-test', userId: 1 }),
  },
  {
    label: 'Force 503 Header',
    method: 'GET',
    url: '/users/2',
    headers: { 'X-Chaos-Force': '503' },
  },
  { label: 'TCP Drop (/comments)', method: 'GET', url: '/posts/1/comments' },
  { label: 'Mid-Stream Cut (/albums)', method: 'GET', url: '/albums/1' },
  { label: 'Mock Replace (/photos)', method: 'GET', url: '/photos' },
];

async function firePreset(preset: SimPreset): Promise<void> {
  try {
    const res = await fetch(preset.url, {
      method: preset.method,
      headers: preset.headers,
      body: preset.body,
      cache: 'no-store',
    });
    await res.text();
  } catch {
    // Expected when TCP RST or mid-stream cut terminates the socket
  }
}

interface TrafficSimulatorProps {
  activePreset: string;
  onApplyPreset: (preset: string, label: string) => Promise<void>;
}

export function TrafficSimulator({ activePreset, onApplyPreset }: TrafficSimulatorProps) {
  const [sending, setSending] = useState(false);

  const runBurst = async () => {
    if (sending) return;
    setSending(true);
    try {
      await Promise.allSettled(PRESETS.map((p) => firePreset(p)));
    } finally {
      setSending(false);
    }
  };

  return (
    <div className="sim-bar">
      <div className="sim-group">
        <span className="sim-label">Network Profile:</span>
        <div className="filter-pills">
          {(
            [
              ['default', '📄 YAML Rules'],
              ['clean', '🟢 Clean Network'],
              ['slow_3g', '📱 Slow 3G'],
              ['error_storm', '🔥 429/503 Storm'],
            ] as [string, string][]
          ).map(([key, label]) => (
            <button
              key={key}
              type="button"
              className={`pill ${activePreset === key ? 'pill-active' : ''}`}
              onClick={() => void onApplyPreset(key, label)}
            >
              {label}
            </button>
          ))}
        </div>
      </div>

      <div className="sim-divider" />

      <div className="sim-group">
        <span className="sim-label">Simulate:</span>
        <button
          type="button"
          className="btn btn-primary btn-xs"
          onClick={() => void runBurst()}
          disabled={sending}
        >
          <span className="btn-dot" />
          {sending ? 'Sending...' : 'Traffic Burst (8 reqs)'}
        </button>

        <div className="sim-chips">
          <button
            type="button"
            className="btn btn-ghost"
            onClick={() => void firePreset(PRESETS[2])}
          >
            JSON Patch
          </button>
          <button
            type="button"
            className="btn btn-ghost"
            onClick={() => void firePreset(PRESETS[3])}
          >
            POST 429
          </button>
          <button
            type="button"
            className="btn btn-ghost"
            onClick={() => void firePreset(PRESETS[4])}
          >
            Force 503
          </button>
          <button
            type="button"
            className="btn btn-ghost"
            onClick={() => void firePreset(PRESETS[5])}
          >
            TCP Drop
          </button>
        </div>
      </div>
    </div>
  );
}

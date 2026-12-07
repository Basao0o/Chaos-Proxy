import { useState } from 'react';
import type { QuickRuleDraft, RulesConfigResponse, StatsSnapshot } from '../types';
import { QuickRuleForm } from './QuickRuleForm';

interface RulesPanelProps {
  config: RulesConfigResponse | null;
  stats: StatsSnapshot;
  activeRuleFilter: string | null;
  onSelectRule: (ruleName: string | null) => void;
  onToggleRule: (name: string, disabled: boolean) => Promise<void>;
  onChangeProbability: (name: string, prob: number) => Promise<void>;
  onDeleteRule: (name: string) => Promise<void>;
  onCreateRule: (draft: QuickRuleDraft) => Promise<string | null>;
  onClose: () => void;
}

export function RulesPanel({
  config,
  stats,
  activeRuleFilter,
  onSelectRule,
  onToggleRule,
  onChangeProbability,
  onDeleteRule,
  onCreateRule,
  onClose,
}: RulesPanelProps) {
  const [showAdd, setShowAdd] = useState(false);
  const rules = config?.rules ?? [];

  return (
    <aside className="side-panel side-panel-wide">
      <div className="panel-header">
        <div>
          <span className="panel-eyebrow">Rule Management</span>
          <h3 className="panel-title">Active Rules ({rules.length})</h3>
        </div>
        <div style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
          <button
            type="button"
            className="btn btn-primary btn-xs"
            onClick={() => setShowAdd((v) => !v)}
          >
            {showAdd ? 'Close Form' : '+ New Rule'}
          </button>
          <button type="button" className="icon-close" onClick={onClose} aria-label="Close">
            ✕
          </button>
        </div>
      </div>

      <div className="panel-body">
        {showAdd && (
          <QuickRuleForm
            onSubmit={onCreateRule}
            onCancel={() => setShowAdd(false)}
          />
        )}

        <p className="panel-hint">
          Toggle rules on/off or drag the probability slider in real time. Click a rule name to
          filter logs.
        </p>

        <div className="rules-stack">
          {rules.map((rule) => {
            const rStats = stats.rules?.[rule.name];
            const selected = activeRuleFilter === rule.name;
            const pct = Math.round(rule.probability * 100);

            return (
              <div
                key={rule.name}
                className={`rule-card ${selected ? 'rule-card-active' : ''} ${rule.disabled ? 'rule-card-disabled' : ''}`}
              >
                <div className="rule-card-top">
                  <button
                    type="button"
                    className="rule-name-btn mono"
                    onClick={() => onSelectRule(selected ? null : rule.name)}
                    title="Click to filter live logs by this rule"
                  >
                    {rule.name}
                  </button>

                  <div className="rule-controls">
                    <label
                      className="switch"
                      title={rule.disabled ? 'Enable rule' : 'Disable rule'}
                    >
                      <input
                        type="checkbox"
                        checked={!rule.disabled}
                        onChange={(e) => void onToggleRule(rule.name, !e.target.checked)}
                      />
                      <span className="switch-slider" />
                    </label>
                    <button
                      type="button"
                      className="rule-del-btn"
                      title="Delete rule"
                      onClick={() => {
                        if (activeRuleFilter === rule.name) onSelectRule(null);
                        void onDeleteRule(rule.name);
                      }}
                    >
                      🗑
                    </button>
                  </div>
                </div>

                <div className="rule-slider-row">
                  <input
                    type="range"
                    min={0}
                    max={100}
                    step={5}
                    value={pct}
                    disabled={rule.disabled}
                    className="prob-slider"
                    onChange={(e) =>
                      void onChangeProbability(rule.name, Number(e.target.value) / 100)
                    }
                  />
                  <span className="rule-pct mono">{pct}%</span>
                </div>

                <div className="rule-matcher mono">
                  <span className="rule-methods">
                    {rule.methods && rule.methods.length > 0 ? rule.methods.join('|') : 'ANY'}
                  </span>{' '}
                  <span>{rule.path_matcher}</span>
                  {rule.headers_count > 0 && (
                    <span className="rule-hdr">+{rule.headers_count} hdr</span>
                  )}
                </div>

                <div className="rule-bottom">
                  <div className="chip-group">
                    {rule.faults.map((f) => (
                      <span key={f} className="fault-chip mono">
                        {f}
                      </span>
                    ))}
                  </div>
                  <span className="rule-hits mono">
                    {rStats ? `${rStats.triggered}/${rStats.matched} hits` : '0 hits'}
                  </span>
                </div>
              </div>
            );
          })}
        </div>
      </div>
    </aside>
  );
}

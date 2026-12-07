export interface LogEntry {
  id: number;
  timestamp: string;
  method: string;
  path: string;
  query?: string;
  remote_addr?: string;
  request_headers?: Record<string, string>;
  status_code: number;
  duration_ms: number;
  rule_name?: string;
  rule_matched: boolean;
  triggered: boolean;
  added_latency_ms: number;
  status_fault: boolean;
  aborted: boolean;
  abort_mode?: string;
  json_mutated: boolean;
  json_mode?: string;
  canceled: boolean;
  response_preview?: string;
  original_preview?: string;
}

export interface RuleSnapshot {
  matched: number;
  triggered: number;
  latency: number;
  status: number;
  aborted: number;
  json_overrides: number;
}

export interface StatsSnapshot {
  uptime_seconds: number;
  total_requests: number;
  passed_requests: number;
  faulted_requests: number;
  latency_faults: number;
  total_added_latency_ms: number;
  status_faults: number;
  aborted_connections: number;
  json_overrides: number;
  client_canceled: number;
  config_reloads: number;
  config_reload_errors: number;
  rules: Record<string, RuleSnapshot>;
}

export interface RuleConfigDTO {
  name: string;
  disabled: boolean;
  methods: string[] | null;
  path_matcher: string;
  headers_count: number;
  probability: number;
  faults: string[];
}

export interface RulesConfigResponse {
  listen: string;
  target: string;
  timeout: string;
  paused: boolean;
  preset: string;
  rules: RuleConfigDTO[];
}

export interface QuickRuleDraft {
  name?: string;
  method: string;
  path_mode: 'exact' | 'prefix';
  path: string;
  probability: number;
  fault_type: 'latency' | 'status' | 'abort' | 'json_patch';
  delay_ms: number;
  jitter_ms: number;
  status_code: number;
  abort_mode: 'tcp_rst' | 'mid_stream';
  json_patch: string;
}

export type StreamPayload =
  | {
      type: 'init';
      entries: LogEntry[];
      stats: StatsSnapshot;
    }
  | {
      type: 'request';
      entry: LogEntry;
      stats: StatsSnapshot;
    }
  | {
      type: 'reload' | 'clear';
      stats: StatsSnapshot;
    };

export type ConnectionState = 'connecting' | 'connected' | 'disconnected';
export type OutcomeFilter = 'all' | 'fault' | 'pass' | 'drop' | 'json' | 'status';

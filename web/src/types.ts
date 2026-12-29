export type Severity = 'none' | 'digest' | 'patch' | 'minor' | 'major'
export type Policy = 'notify' | 'auto-patch' | 'auto-minor' | 'pin'
export type Outcome = 'succeeded' | 'rolled_back' | 'aborted' | 'failed' | 'dry_run'

export interface ReleaseNote {
  tag: string
  name?: string
  url?: string
  published_at?: string
  excerpt?: string
}

export interface ChangelogSummary {
  repo?: string
  compare_url?: string
  releases?: ReleaseNote[]
  has_breaking_changes: boolean
  breaking_highlights?: string[]
  has_security_fix: boolean
  security_advisories?: string[]
}

export interface ServiceStatus {
  id: string
  project: string
  service: string
  container_name?: string
  compose_file: string
  profiles?: string[]
  policy: Policy
  current_image: string
  current_tag?: string
  current_digest?: string
  is_digest_only: boolean
  registry: string
  repository: string
  has_update: boolean
  candidate_tag?: string
  candidate_image?: string
  candidate_digest?: string
  severity: Severity
  latest_patch_tag?: string
  latest_minor_tag?: string
  latest_major_tag?: string
  auto_apply_eligible: boolean
  auto_apply_tag?: string
  coupled_services?: string[]
  changelog?: ChangelogSummary
  scanned_at: string
  error?: string
}

export interface ScanReport {
  scanned_at: string
  duration_ms: number
  total_services: number
  outdated_count: number
  error_count: number
  by_severity: Record<string, number>
  services: ServiceStatus[]
}

export interface CheckResult {
  name: string
  type: string
  passed: boolean
  message: string
  duration_ms: number
}

export interface RolloutRecord {
  id: string
  project: string
  service: string
  affected_services: string[]
  from_image: string
  to_image: string
  previous_digest?: string
  new_digest?: string
  outcome: Outcome
  failure_reason?: string
  backup_output?: string
  captured_logs?: string
  rollback_verified?: boolean
  checks?: CheckResult[]
  unified_diff?: string
  git_commit?: string
  triggered_by: string
  started_at: string
  finished_at: string
  duration_ms: number
}

export interface OverviewResponse {
  scanning: boolean
  scan_interval: string
  default_policy: Policy
  git_enabled: boolean
  report: ScanReport | null
  dismissed: Record<string, string>
  recent_history: RolloutRecord[]
  rollouts_succeeded: number
  rollouts_rolledback: number
}

export interface FilePatch {
  path: string
  unified_diff: string
}

export interface PatchPreview {
  files: FilePatch[]
  affected_services: string[]
  old_image: string
  new_image: string
}

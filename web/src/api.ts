import type { OverviewResponse, PatchPreview, RolloutRecord, ScanReport } from './types'

const TOKEN_STORAGE_KEY = 'rollpin_api_token'

export function getStoredToken(): string {
  return localStorage.getItem(TOKEN_STORAGE_KEY) || ''
}

export function setStoredToken(token: string): void {
  if (token) {
    localStorage.setItem(TOKEN_STORAGE_KEY, token)
  } else {
    localStorage.removeItem(TOKEN_STORAGE_KEY)
  }
}

export class UnauthorizedError extends Error {
  constructor() {
    super('Authentication required')
    this.name = 'UnauthorizedError'
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    ...((init?.headers as Record<string, string>) || {}),
  }
  const token = getStoredToken()
  if (token) {
    headers['Authorization'] = `Bearer ${token}`
  }

  const res = await fetch(path, { ...init, headers })
  if (res.status === 401) {
    throw new UnauthorizedError()
  }
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    throw new Error((data as { error?: string }).error || `Request failed (HTTP ${res.status})`)
  }
  return data as T
}

export const api = {
  overview(): Promise<OverviewResponse> {
    return request<OverviewResponse>('/api/v1/overview')
  },
  triggerScan(changelogs = true): Promise<ScanReport> {
    return request<ScanReport>('/api/v1/scan', {
      method: 'POST',
      body: JSON.stringify({ changelogs }),
    })
  },
  previewDiff(project: string, service: string, tag: string): Promise<PatchPreview> {
    const q = new URLSearchParams({ project, service, tag })
    return request<PatchPreview>(`/api/v1/diff?${q.toString()}`)
  },
  rollout(payload: {
    project: string
    service: string
    target_tag: string
    dry_run?: boolean
    skip_backup?: boolean
  }): Promise<RolloutRecord> {
    return request<RolloutRecord>('/api/v1/rollout', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
  },
  rollback(project: string, service: string, targetImage?: string): Promise<RolloutRecord> {
    return request<RolloutRecord>('/api/v1/rollback', {
      method: 'POST',
      body: JSON.stringify({ project, service, target_image: targetImage }),
    })
  },
  dismiss(project: string, service: string, tag: string): Promise<void> {
    return request('/api/v1/dismiss', {
      method: 'POST',
      body: JSON.stringify({ project, service, tag }),
    })
  },
  history(): Promise<{ history: RolloutRecord[] }> {
    return request<{ history: RolloutRecord[] }>('/api/v1/history')
  },
}

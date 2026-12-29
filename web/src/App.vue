<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, getStoredToken, setStoredToken, UnauthorizedError } from './api'
import ApprovalModal from './components/ApprovalModal.vue'
import HistoryList from './components/HistoryList.vue'
import type { OverviewResponse, RolloutRecord, ServiceStatus } from './types'

const overview = ref<OverviewResponse | null>(null)
const history = ref<RolloutRecord[]>([])
const loading = ref(true)
const scanning = ref(false)
const errorBanner = ref('')
const needsAuth = ref(false)
const tokenInput = ref(getStoredToken())

const activeTab = ref<'services' | 'history'>('services')
const filterMode = ref<'outdated' | 'all' | 'patch' | 'minor' | 'major' | 'alerts'>('outdated')
const search = ref('')
const expandedChangelogs = ref<Record<string, boolean>>({})

const modalService = ref<ServiceStatus | null>(null)
const modalTag = ref('')
const rollingBackId = ref('')

async function refresh() {
  loading.value = true
  errorBanner.value = ''
  try {
    const [ov, hist] = await Promise.all([api.overview(), api.history()])
    overview.value = ov
    history.value = hist.history || []
    needsAuth.value = false
  } catch (err) {
    if (err instanceof UnauthorizedError) {
      needsAuth.value = true
    } else {
      errorBanner.value = err instanceof Error ? err.message : String(err)
    }
  } finally {
    loading.value = false
  }
}

async function triggerScan() {
  scanning.value = true
  errorBanner.value = ''
  try {
    await api.triggerScan(true)
    await refresh()
  } catch (err) {
    errorBanner.value = err instanceof Error ? err.message : String(err)
  } finally {
    scanning.value = false
  }
}

function submitToken() {
  setStoredToken(tokenInput.value.trim())
  void refresh()
}

function openApprove(svc: ServiceStatus, tag?: string) {
  modalService.value = svc
  modalTag.value = tag || svc.candidate_tag || ''
}

async function toggleDismiss(svc: ServiceStatus) {
  const dismissed = overview.value?.dismissed?.[svc.id]
  const nextTag = dismissed === svc.candidate_tag ? '' : svc.candidate_tag || ''
  try {
    await api.dismiss(svc.project, svc.service, nextTag)
    await refresh()
  } catch (err) {
    errorBanner.value = err instanceof Error ? err.message : String(err)
  }
}

async function handleManualRollback(rec: RolloutRecord) {
  if (!confirm(`Roll back ${rec.project}/${rec.service} to ${rec.from_image}?`)) return
  rollingBackId.value = rec.id
  try {
    await api.rollback(rec.project, rec.service, rec.from_image)
    await refresh()
  } catch (err) {
    errorBanner.value = err instanceof Error ? err.message : String(err)
  } finally {
    rollingBackId.value = ''
  }
}

function toggleChangelog(id: string) {
  expandedChangelogs.value[id] = !expandedChangelogs.value[id]
}

const services = computed(() => overview.value?.report?.services || [])

const filteredServices = computed(() => {
  const q = search.value.trim().toLowerCase()
  return services.value.filter((svc) => {
    if (q) {
      const hay = `${svc.id} ${svc.current_image} ${svc.candidate_tag || ''} ${svc.registry}`.toLowerCase()
      if (!hay.includes(q)) return false
    }
    switch (filterMode.value) {
      case 'outdated':
        return svc.has_update
      case 'patch':
        return svc.has_update && svc.severity === 'patch'
      case 'minor':
        return svc.has_update && svc.severity === 'minor'
      case 'major':
        return svc.has_update && svc.severity === 'major'
      case 'alerts':
        return Boolean(svc.changelog?.has_security_fix || svc.changelog?.has_breaking_changes)
      default:
        return true
    }
  })
})

function severityClass(sev: string): string {
  switch (sev) {
    case 'patch':
      return 'badge-patch'
    case 'minor':
      return 'badge-minor'
    case 'major':
      return 'badge-major'
    default:
      return 'badge-ok'
  }
}

function relativeTime(iso?: string): string {
  if (!iso) return 'Never'
  const diffSec = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000))
  if (diffSec < 60) return `${diffSec}s ago`
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m ago`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h ago`
  return `${Math.floor(diffSec / 86400)}d ago`
}

onMounted(() => {
  void refresh()
})
</script>

<template>
  <div class="container">
    <header class="topbar">
      <div class="brand">
        <div class="brand-mark">rp</div>
        <div>
          <h1>rollpin</h1>
          <div class="brand-sub">Safe Pinned-Container Upgrade &amp; Auto-Rollback Manager</div>
        </div>
      </div>

      <div class="topbar-actions">
        <span v-if="overview?.report" style="font-size: 12px; color: var(--muted)">
          Last scan: {{ relativeTime(overview.report.scanned_at) }}
        </span>
        <a href="/metrics" target="_blank" class="btn btn-sm">Prometheus /metrics</a>
        <button class="btn btn-primary btn-sm" :disabled="scanning || needsAuth" @click="triggerScan">
          {{ scanning ? 'Scanning Registries...' : 'Scan Now' }}
        </button>
      </div>
    </header>

    <div v-if="needsAuth" class="service-card" style="max-width: 440px; margin: 40px auto">
      <h2 style="margin-top: 0; font-size: 17px">API Token Required</h2>
      <p style="font-size: 13px; color: var(--muted)">
        This rollpin instance is protected by an API token (or forward-auth proxy header).
      </p>
      <div style="display: flex; gap: 8px">
        <input
          v-model="tokenInput"
          type="password"
          placeholder="Bearer API token"
          class="search-input"
          @keyup.enter="submitToken"
        />
        <button class="btn btn-primary" @click="submitToken">Unlock</button>
      </div>
    </div>

    <template v-else>
      <div v-if="errorBanner" class="banner banner-error">{{ errorBanner }}</div>

      <section class="kpi-grid">
        <div class="kpi-card">
          <div class="kpi-label">Tracked Services</div>
          <div class="kpi-value">{{ overview?.report?.total_services ?? 0 }}</div>
          <div class="kpi-sub">Default policy: {{ overview?.default_policy || 'notify' }}</div>
        </div>
        <div class="kpi-card">
          <div class="kpi-label">Updates Available</div>
          <div class="kpi-value" :style="{ color: (overview?.report?.outdated_count || 0) > 0 ? 'var(--accent)' : 'var(--green)' }">
            {{ overview?.report?.outdated_count ?? 0 }}
          </div>
          <div class="kpi-sub">
            {{ overview?.report?.by_severity?.patch || 0 }} patch ·
            {{ overview?.report?.by_severity?.minor || 0 }} minor ·
            {{ overview?.report?.by_severity?.major || 0 }} major
          </div>
        </div>
        <div class="kpi-card">
          <div class="kpi-label">Verified Rollouts</div>
          <div class="kpi-value" style="color: var(--green)">{{ overview?.rollouts_succeeded ?? 0 }}</div>
          <div class="kpi-sub">Git auto-commit: {{ overview?.git_enabled ? 'on' : 'off' }}</div>
        </div>
        <div class="kpi-card">
          <div class="kpi-label">Auto-Rollbacks</div>
          <div class="kpi-value" :style="{ color: (overview?.rollouts_rolledback || 0) > 0 ? 'var(--amber)' : 'var(--text)' }">
            {{ overview?.rollouts_rolledback ?? 0 }}
          </div>
          <div class="kpi-sub">Scan interval: {{ overview?.scan_interval || '6h' }}</div>
        </div>
      </section>

      <div class="tabs">
        <div class="tab-group">
          <button class="tab-btn" :class="{ active: activeTab === 'services' }" @click="activeTab = 'services'">
            Updates &amp; Services ({{ services.length }})
          </button>
          <button class="tab-btn" :class="{ active: activeTab === 'history' }" @click="activeTab = 'history'">
            Rollout History ({{ history.length }})
          </button>
        </div>
      </div>

      <template v-if="activeTab === 'services'">
        <div class="filters">
          <button class="pill" :class="{ active: filterMode === 'outdated' }" @click="filterMode = 'outdated'">
            Updates Available
          </button>
          <button class="pill" :class="{ active: filterMode === 'all' }" @click="filterMode = 'all'">
            All Services
          </button>
          <button class="pill" :class="{ active: filterMode === 'patch' }" @click="filterMode = 'patch'">Patch</button>
          <button class="pill" :class="{ active: filterMode === 'minor' }" @click="filterMode = 'minor'">Minor</button>
          <button class="pill" :class="{ active: filterMode === 'major' }" @click="filterMode = 'major'">Major</button>
          <button class="pill" :class="{ active: filterMode === 'alerts' }" @click="filterMode = 'alerts'">
            Security / Breaking
          </button>
          <input v-model="search" class="search-input" placeholder="Filter by project, service, or image..." />
        </div>

        <div v-if="loading && !overview" class="empty-state">Loading rollpin state...</div>
        <div v-else-if="filteredServices.length === 0" class="empty-state">
          <template v-if="services.length === 0">
            No scan results yet. Click <strong>Scan Now</strong> to inspect your pinned Compose stacks.
          </template>
          <template v-else>
            No services match the active filter.
          </template>
        </div>

        <div v-else class="card-list">
          <article
            v-for="svc in filteredServices"
            :key="svc.id"
            class="service-card"
            :class="{ dismissed: overview?.dismissed?.[svc.id] === svc.candidate_tag && svc.has_update }"
          >
            <div class="card-head">
              <div>
                <div class="service-title">
                  <span class="service-name">{{ svc.id }}</span>
                  <span v-if="svc.has_update" class="badge" :class="severityClass(svc.severity)">
                    {{ svc.severity }}
                  </span>
                  <span v-else-if="svc.is_digest_only" class="badge badge-muted">digest pin</span>
                  <span v-else-if="svc.error" class="badge badge-major">scan error</span>
                  <span v-else class="badge badge-ok">up to date</span>

                  <span class="badge badge-policy">{{ svc.policy }}</span>

                  <span v-if="svc.changelog?.has_security_fix" class="badge badge-sec">
                    {{
                      svc.changelog.security_advisories?.length
                        ? svc.changelog.security_advisories.slice(0, 2).join(', ')
                        : 'security fix'
                    }}
                  </span>
                  <span v-if="svc.changelog?.has_breaking_changes" class="badge badge-break">breaking</span>
                </div>

                <div class="version-row">
                  <span class="tag-chip">{{ svc.current_tag || svc.current_image }}</span>
                  <template v-if="svc.has_update">
                    <span style="color: var(--muted)">→</span>
                    <span class="tag-chip new">{{ svc.candidate_tag }}</span>
                    <span
                      v-if="svc.latest_patch_tag && svc.latest_patch_tag !== svc.candidate_tag"
                      style="font-size: 12px; color: var(--muted)"
                    >
                      (safe patch: {{ svc.latest_patch_tag }})
                    </span>
                  </template>
                </div>

                <div class="card-meta">
                  <span>{{ svc.registry }}/{{ svc.repository }}</span>
                  <span v-if="svc.coupled_services?.length">
                    Coupled with: {{ svc.coupled_services.join(', ') }}
                  </span>
                  <span v-if="svc.error" style="color: #fca5a5">{{ svc.error }}</span>
                </div>
              </div>

              <div v-if="svc.has_update" class="card-actions">
                <button
                  v-if="svc.changelog?.releases?.length || svc.changelog?.compare_url"
                  class="btn btn-sm"
                  @click="toggleChangelog(svc.id)"
                >
                  {{ expandedChangelogs[svc.id] ? 'Hide Notes' : 'Release Notes' }}
                </button>
                <button
                  v-if="svc.latest_patch_tag && svc.latest_patch_tag !== svc.candidate_tag"
                  class="btn btn-sm"
                  @click="openApprove(svc, svc.latest_patch_tag)"
                >
                  Apply Patch ({{ svc.latest_patch_tag }})
                </button>
                <button class="btn btn-sm btn-primary" @click="openApprove(svc, svc.candidate_tag)">
                  Preview &amp; Approve
                </button>
                <button class="btn btn-sm" @click="toggleDismiss(svc)">
                  {{ overview?.dismissed?.[svc.id] === svc.candidate_tag ? 'Restore' : 'Dismiss' }}
                </button>
              </div>
            </div>

            <div v-if="expandedChangelogs[svc.id] && svc.changelog" class="changelog-box">
              <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 8px">
                <strong>Upstream Release Notes ({{ svc.changelog.repo }})</strong>
                <a v-if="svc.changelog.compare_url" :href="svc.changelog.compare_url" target="_blank">
                  View GitHub Compare ↗
                </a>
              </div>
              <div
                v-for="rel in svc.changelog.releases"
                :key="rel.tag"
                style="padding: 8px 0; border-top: 1px solid var(--border)"
              >
                <div style="display: flex; justify-content: space-between; gap: 8px">
                  <a :href="rel.url" target="_blank" style="font-weight: 600; font-family: var(--mono)">
                    {{ rel.name || rel.tag }}
                  </a>
                  <span style="color: var(--muted); font-size: 11px">{{ rel.published_at?.slice(0, 10) }}</span>
                </div>
                <pre
                  v-if="rel.excerpt"
                  style="margin: 6px 0 0; white-space: pre-wrap; font-family: inherit; color: var(--muted)"
                >{{ rel.excerpt }}</pre>
              </div>
            </div>
          </article>
        </div>
      </template>

      <HistoryList
        v-else
        :history="history"
        :rolling-back-id="rollingBackId"
        @rollback="handleManualRollback"
      />
    </template>

    <ApprovalModal
      :service="modalService"
      :initial-tag="modalTag"
      @close="modalService = null"
      @completed="refresh()"
    />
  </div>
</template>

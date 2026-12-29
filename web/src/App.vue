<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, getStoredToken, setStoredToken, UnauthorizedError } from './api'
import ApprovalModal from './components/ApprovalModal.vue'
import HistoryList from './components/HistoryList.vue'
import Icon from './components/Icon.vue'
import { formatInterval, formatRelativeTime, shortDigest } from './utils/format'
import type { OverviewResponse, RolloutRecord, ServiceStatus } from './types'

const THEME_STORAGE_KEY = 'rollpin_theme'

const overview = ref<OverviewResponse | null>(null)
const history = ref<RolloutRecord[]>([])
const loading = ref(true)
const scanning = ref(false)
const errorBanner = ref('')
const needsAuth = ref(false)
const tokenInput = ref(getStoredToken())
const theme = ref<'dark' | 'light'>('dark')

const activeTab = ref<'services' | 'history'>('services')
const filterMode = ref<'outdated' | 'all' | 'patch' | 'minor' | 'major' | 'alerts'>('outdated')
const search = ref('')
const expandedNotes = ref<Record<string, boolean>>({})

const modalService = ref<ServiceStatus | null>(null)
const modalTag = ref('')
const rollingBackId = ref('')

function applyTheme(next: 'dark' | 'light') {
  theme.value = next
  document.documentElement.setAttribute('data-theme', next)
  localStorage.setItem(THEME_STORAGE_KEY, next)
}

function toggleTheme() {
  applyTheme(theme.value === 'dark' ? 'light' : 'dark')
}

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

function toggleNotes(id: string) {
  expandedNotes.value[id] = !expandedNotes.value[id]
}

const services = computed(() => overview.value?.report?.services || [])

const alertCount = computed(
  () =>
    services.value.filter(
      (s) => s.changelog?.has_security_fix || s.changelog?.has_breaking_changes,
    ).length,
)

const filteredServices = computed(() => {
  const q = search.value.trim().toLowerCase()
  return services.value.filter((svc) => {
    if (q) {
      const hay =
        `${svc.id} ${svc.current_image} ${svc.candidate_tag || ''} ${svc.registry} ${svc.repository}`.toLowerCase()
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

const groupedProjects = computed(() => {
  const map = new Map<string, ServiceStatus[]>()
  for (const svc of filteredServices.value) {
    const list = map.get(svc.project) || []
    list.push(svc)
    map.set(svc.project, list)
  }
  return Array.from(map.entries()).map(([project, items]) => ({
    project,
    items,
  }))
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
      return 'badge-current'
  }
}

function severityLabel(sev: string): string {
  switch (sev) {
    case 'patch':
      return 'Patch'
    case 'minor':
      return 'Minor'
    case 'major':
      return 'Major'
    default:
      return 'Current'
  }
}

function securitySummary(svc: ServiceStatus): string {
  const advs = svc.changelog?.security_advisories || []
  if (advs.length === 0) return 'Security fix'
  if (advs.length === 1) return advs[0]
  return `${advs.length} advisories`
}

onMounted(() => {
  const saved = localStorage.getItem(THEME_STORAGE_KEY)
  if (saved === 'light' || saved === 'dark') {
    applyTheme(saved)
  } else if (window.matchMedia('(prefers-color-scheme: light)').matches) {
    applyTheme('light')
  } else {
    applyTheme('dark')
  }
  void refresh()
})
</script>

<template>
  <div class="app-shell">
    <header class="topbar">
      <div class="topbar-inner">
        <div class="brand">
          <div class="brand-mark" aria-hidden="true">
            <Icon name="pin" :size="18" />
          </div>
          <div class="brand-text">
            <h1 class="brand-title">rollpin</h1>
            <span class="brand-subtitle">Pinned Container Rollouts &amp; Auto-Rollback</span>
          </div>
        </div>

        <div class="topbar-actions">
          <span v-if="overview?.report" class="status-meta" aria-live="polite">
            <span class="status-dot" :class="{ pulsing: scanning }" />
            <span>{{ scanning ? 'Scanning...' : formatRelativeTime(overview.report.scanned_at) }}</span>
          </span>

          <div class="topbar-controls">
            <a href="/metrics" target="_blank" class="btn btn-ghost btn-sm" title="Open Prometheus /metrics">
              <Icon name="metrics" :size="15" />
              <span>Metrics</span>
            </a>

            <button
              class="btn btn-ghost btn-icon btn-sm"
              :aria-label="theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'"
              :title="theme === 'dark' ? 'Light theme' : 'Dark theme'"
              @click="toggleTheme"
            >
              <Icon :name="theme === 'dark' ? 'sun' : 'moon'" :size="15" />
            </button>

            <button
              class="btn btn-primary btn-sm"
              :disabled="scanning || needsAuth"
              @click="triggerScan"
            >
              <Icon name="refresh" :size="14" />
              <span>{{ scanning ? 'Scanning...' : 'Scan' }}</span>
            </button>
          </div>
        </div>
      </div>
    </header>

    <main class="main-content">
      <section v-if="needsAuth" class="auth-card">
        <div>
          <h2 class="modal-title">API Token Required</h2>
          <p class="brand-subtitle">
            Authenticate with your rollpin Bearer token or forward-auth proxy header.
          </p>
        </div>
        <form class="auth-form" @submit.prevent="submitToken">
          <input
            v-model="tokenInput"
            type="password"
            placeholder="Bearer API token"
            class="input search-field"
            autocomplete="current-password"
          />
          <button type="submit" class="btn btn-primary">Unlock</button>
        </form>
      </section>

      <template v-else>
        <div v-if="errorBanner" class="callout danger" role="alert">{{ errorBanner }}</div>

        <!-- 24-Column Responsive KPI Strip -->
        <section class="grid-24" aria-label="Operational summary">
          <div class="kpi-tile">
            <div class="kpi-header">
              <span class="kpi-label">Tracked Services</span>
            </div>
            <div class="kpi-value">{{ overview?.report?.total_services ?? 0 }}</div>
            <div class="kpi-caption">Policy: {{ overview?.default_policy || 'notify' }}</div>
          </div>

          <div class="kpi-tile">
            <div class="kpi-header">
              <span class="kpi-label">Updates Available</span>
            </div>
            <div
              class="kpi-value"
              :class="(overview?.report?.outdated_count || 0) > 0 ? 'accent' : 'success'"
            >
              {{ overview?.report?.outdated_count ?? 0 }}
            </div>
            <div class="kpi-caption">
              <span>{{ overview?.report?.by_severity?.patch || 0 }} patch</span>
              <span>·</span>
              <span>{{ overview?.report?.by_severity?.minor || 0 }} minor</span>
              <span>·</span>
              <span>{{ overview?.report?.by_severity?.major || 0 }} major</span>
            </div>
          </div>

          <div class="kpi-tile">
            <div class="kpi-header">
              <span class="kpi-label">Verified Rollouts</span>
            </div>
            <div class="kpi-value success">{{ overview?.rollouts_succeeded ?? 0 }}</div>
            <div class="kpi-caption">Git commit: {{ overview?.git_enabled ? 'enabled' : 'off' }}</div>
          </div>

          <div class="kpi-tile">
            <div class="kpi-header">
              <span class="kpi-label">Auto-Rollbacks</span>
            </div>
            <div
              class="kpi-value"
              :class="(overview?.rollouts_rolledback || 0) > 0 ? 'warning' : ''"
            >
              {{ overview?.rollouts_rolledback ?? 0 }}
            </div>
            <div class="kpi-caption">Every {{ formatInterval(overview?.scan_interval) }}</div>
          </div>
        </section>

        <!-- Navigation & Filter Workspace Bar -->
        <section class="workspace-bar">
          <div class="segmented-control" role="tablist" aria-label="Workspace views">
            <button
              role="tab"
              :aria-selected="activeTab === 'services'"
              class="segmented-item"
              :class="{ active: activeTab === 'services' }"
              @click="activeTab = 'services'"
            >
              <span>Services</span>
              <span class="count-chip">{{ services.length }}</span>
            </button>
            <button
              role="tab"
              :aria-selected="activeTab === 'history'"
              class="segmented-item"
              :class="{ active: activeTab === 'history' }"
              @click="activeTab = 'history'"
            >
              <span>History</span>
              <span class="count-chip">{{ history.length }}</span>
            </button>
          </div>

          <div v-if="activeTab === 'services'" class="filter-toolbar">
            <div class="filter-pills" role="group" aria-label="Filter services">
              <button
                class="filter-pill"
                :class="{ active: filterMode === 'outdated' }"
                @click="filterMode = 'outdated'"
              >
                Updates ({{ overview?.report?.outdated_count ?? 0 }})
              </button>
              <button
                class="filter-pill"
                :class="{ active: filterMode === 'all' }"
                @click="filterMode = 'all'"
              >
                All ({{ services.length }})
              </button>
              <button
                class="filter-pill"
                :class="{ active: filterMode === 'patch' }"
                @click="filterMode = 'patch'"
              >
                Patch
              </button>
              <button
                class="filter-pill"
                :class="{ active: filterMode === 'minor' }"
                @click="filterMode = 'minor'"
              >
                Minor
              </button>
              <button
                class="filter-pill"
                :class="{ active: filterMode === 'major' }"
                @click="filterMode = 'major'"
              >
                Major
              </button>
              <button
                class="filter-pill"
                :class="{ active: filterMode === 'alerts' }"
                @click="filterMode = 'alerts'"
              >
                Alerts ({{ alertCount }})
              </button>
            </div>

            <div class="search-wrap">
              <span class="search-icon"><Icon name="search" :size="15" /></span>
              <input
                v-model="search"
                type="search"
                class="input search-field"
                placeholder="Search stacks or images..."
                aria-label="Search stacks or images"
              />
            </div>
          </div>
        </section>

        <!-- Services Grouped by Compose Project -->
        <section v-if="activeTab === 'services'">
          <div v-if="loading && !overview" class="empty-state">Loading rollpin state...</div>
          <div v-else-if="groupedProjects.length === 0" class="empty-state">
            <Icon name="check" :size="24" />
            <div v-if="services.length === 0">
              No scan results yet. Select <strong>Scan</strong> to inspect your Compose stacks.
            </div>
            <div v-else>No services match the active filter.</div>
          </div>

          <div v-else class="project-groups">
            <section
              v-for="group in groupedProjects"
              :key="group.project"
              class="project-section"
              :aria-label="`Compose project ${group.project}`"
            >
              <div class="project-section-header">
                <h2 class="project-title">
                  <Icon name="layers" :size="14" />
                  <span>{{ group.project }}</span>
                  <span class="count-chip">{{ group.items.length }}</span>
                </h2>
              </div>

              <div class="project-list">
                <article
                  v-for="svc in group.items"
                  :key="svc.id"
                  class="service-row"
                  :class="{
                    'is-dismissed':
                      svc.has_update && overview?.dismissed?.[svc.id] === svc.candidate_tag,
                  }"
                >
                  <div class="service-main">
                    <!-- Column 1: Service Identity & Risk Signals -->
                    <div class="service-identity">
                      <div class="service-name-line">
                        <span class="service-name">{{ svc.service }}</span>

                        <span v-if="svc.has_update" class="tag-badge" :class="severityClass(svc.severity)">
                          <span class="dot" />
                          {{ severityLabel(svc.severity) }}
                        </span>
                        <span v-else-if="svc.is_digest_only" class="tag-badge badge-neutral">
                          Digest Pin
                        </span>
                        <span v-else-if="svc.error" class="tag-badge badge-major">
                          <span class="dot" />
                          Scan Error
                        </span>
                        <span v-else class="tag-badge badge-current">
                          <span class="dot" />
                          Current
                        </span>

                        <span
                          v-if="svc.policy !== 'notify'"
                          class="tag-badge badge-neutral"
                        >
                          {{ svc.policy }}
                        </span>
                      </div>

                      <div class="service-repo">
                        {{ svc.registry }}/{{ svc.repository }}
                        <template v-if="svc.coupled_services?.length">
                          · coupled with {{ svc.coupled_services.join(', ') }}
                        </template>
                      </div>

                      <div
                        v-if="svc.changelog?.has_security_fix || svc.changelog?.has_breaking_changes"
                        class="service-signals"
                      >
                        <span
                          v-if="svc.changelog?.has_security_fix"
                          class="tag-badge badge-security"
                          :title="svc.changelog.security_advisories?.join(', ')"
                        >
                          <Icon name="shield" :size="12" />
                          {{ securitySummary(svc) }}
                        </span>
                        <span
                          v-if="svc.changelog?.has_breaking_changes"
                          class="tag-badge badge-breaking"
                        >
                          <Icon name="alert" :size="12" />
                          Breaking
                        </span>
                      </div>
                    </div>

                    <!-- Column 2: Pinned Version Transition -->
                    <div class="version-diff">
                      <span class="version-pair">
                        <span class="version-from">
                          {{
                            svc.current_tag ||
                            (svc.is_digest_only
                              ? shortDigest(svc.current_digest)
                              : svc.current_image)
                          }}
                        </span>
                        <template v-if="svc.has_update">
                          <span class="version-arrow"><Icon name="arrow-right" :size="12" /></span>
                          <span class="version-to">{{ svc.candidate_tag }}</span>
                        </template>
                      </span>
                      <span
                        v-if="svc.latest_patch_tag && svc.latest_patch_tag !== svc.candidate_tag"
                        class="version-hint"
                      >
                        Patch {{ svc.latest_patch_tag }} available
                      </span>
                    </div>

                    <!-- Column 3: Actions -->
                    <div v-if="svc.has_update" class="service-actions">
                      <button
                        class="btn btn-primary btn-sm"
                        @click="openApprove(svc, svc.candidate_tag)"
                      >
                        Review &amp; Approve
                      </button>

                      <button
                        v-if="svc.latest_patch_tag && svc.latest_patch_tag !== svc.candidate_tag"
                        class="btn btn-sm"
                        @click="openApprove(svc, svc.latest_patch_tag)"
                      >
                        Patch
                      </button>

                      <button
                        v-if="svc.changelog?.releases?.length || svc.changelog?.compare_url"
                        class="btn btn-sm"
                        :aria-expanded="Boolean(expandedNotes[svc.id])"
                        @click="toggleNotes(svc.id)"
                      >
                        <span>Notes</span>
                        <Icon
                          :name="expandedNotes[svc.id] ? 'chevron-up' : 'chevron-down'"
                          :size="14"
                        />
                      </button>

                      <button
                        class="btn btn-ghost btn-sm"
                        @click="toggleDismiss(svc)"
                      >
                        {{ overview?.dismissed?.[svc.id] === svc.candidate_tag ? 'Restore' : 'Skip' }}
                      </button>
                    </div>
                  </div>

                  <div v-if="svc.error" class="service-error">{{ svc.error }}</div>

                  <div v-if="expandedNotes[svc.id] && svc.changelog" class="notes-drawer">
                    <div class="notes-header">
                      <span class="notes-title">
                        Release Notes · {{ svc.changelog.repo }}
                      </span>
                      <a
                        v-if="svc.changelog.compare_url"
                        :href="svc.changelog.compare_url"
                        target="_blank"
                        class="history-meta-item"
                      >
                        <span>Compare on GitHub</span>
                        <Icon name="external" :size="12" />
                      </a>
                    </div>

                    <div
                      v-if="svc.changelog.security_advisories?.length"
                      class="advisory-strip"
                    >
                      <span
                        v-for="adv in svc.changelog.security_advisories"
                        :key="adv"
                        class="advisory-code"
                      >
                        {{ adv }}
                      </span>
                    </div>

                    <div
                      v-for="rel in svc.changelog.releases"
                      :key="rel.tag"
                      class="release-item"
                    >
                      <div class="release-item-head">
                        <a :href="rel.url" target="_blank" class="release-tag">
                          {{ rel.name || rel.tag }}
                        </a>
                        <span class="release-date">{{ rel.published_at?.slice(0, 10) }}</span>
                      </div>
                      <p v-if="rel.excerpt" class="release-excerpt">{{ rel.excerpt }}</p>
                    </div>
                  </div>
                </article>
              </div>
            </section>
          </div>
        </section>

        <!-- Rollout & Rollback Audit History -->
        <section v-else aria-label="Rollout and rollback history">
          <HistoryList
            :history="history"
            :rolling-back-id="rollingBackId"
            @rollback="handleManualRollback"
          />
        </section>
      </template>
    </main>

    <ApprovalModal
      :service="modalService"
      :initial-tag="modalTag"
      @close="modalService = null"
      @completed="refresh()"
    />
  </div>
</template>

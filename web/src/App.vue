<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, getStoredToken, setStoredToken, UnauthorizedError } from './api'
import ApprovalModal from './components/ApprovalModal.vue'
import FleetRingWidget from './components/FleetRingWidget.vue'
import HistoryList from './components/HistoryList.vue'
import Icon from './components/Icon.vue'
import RollpinLogo from './components/RollpinLogo.vue'
import StackBarsWidget from './components/StackBarsWidget.vue'
import { formatRelativeTime, shortDigest } from './utils/format'
import type { OverviewResponse, RolloutRecord, ServiceStatus } from './types'

const THEME_STORAGE_KEY = 'rollpin_theme'

const overview = ref<OverviewResponse | null>(null)
const history = ref<RolloutRecord[]>([])
const loading = ref(true)
const scanning = ref(false)
const errorBanner = ref('')
const needsAuth = ref(false)
const tokenInput = ref(getStoredToken())
const theme = ref<'light' | 'dark'>('light')

const activeTab = ref<'services' | 'history'>('services')
const filterMode = ref<'outdated' | 'all' | 'patch' | 'minor' | 'major' | 'alerts'>('outdated')
const selectedStack = ref('')
const search = ref('')
const expandedNotes = ref<Record<string, boolean>>({})

const modalService = ref<ServiceStatus | null>(null)
const modalTag = ref('')
const rollingBackId = ref('')

function applyTheme(next: 'light' | 'dark') {
  theme.value = next
  document.documentElement.setAttribute('data-theme', next)
  localStorage.setItem(THEME_STORAGE_KEY, next)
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

const severityCounts = computed(() => {
  const patch = overview.value?.report?.by_severity?.patch || 0
  const minor = overview.value?.report?.by_severity?.minor || 0
  const major = overview.value?.report?.by_severity?.major || 0
  const total = services.value.length
  const upToDate = Math.max(0, total - (overview.value?.report?.outdated_count || 0))
  return { total, upToDate, patch, minor, major }
})

const filteredServices = computed(() => {
  const q = search.value.trim().toLowerCase()
  return services.value.filter((svc) => {
    if (selectedStack.value && svc.project !== selectedStack.value) return false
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

function statusTone(svc: ServiceStatus): string {
  if (svc.error) return 'major'
  if (svc.is_digest_only) return 'neutral'
  if (!svc.has_update) return 'ok'
  if (svc.severity === 'major') return 'major'
  if (svc.severity === 'minor') return 'minor'
  return 'patch'
}

function statusText(svc: ServiceStatus): string {
  if (svc.error) return 'Scan error'
  if (svc.is_digest_only) return 'Digest pin'
  if (!svc.has_update) return 'Up to date'
  if (svc.severity === 'major') return 'Major'
  if (svc.severity === 'minor') return 'Minor'
  return 'Patch'
}

function securitySummary(svc: ServiceStatus): string {
  const advs = svc.changelog?.security_advisories || []
  if (advs.length === 0) return 'Security fix'
  if (advs.length === 1) return advs[0]
  return `${advs.length} advisories`
}

function initials(name: string): string {
  return name.replace(/[^a-zA-Z0-9]/g, '').slice(0, 2) || 'sv'
}

onMounted(() => {
  const saved = localStorage.getItem(THEME_STORAGE_KEY)
  if (saved === 'dark' || saved === 'light') {
    applyTheme(saved)
  } else {
    applyTheme(window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light')
  }
  void refresh()
})
</script>

<template>
  <div class="app-shell">
    <header class="topbar">
      <div class="topbar-inner">
        <div class="topbar-left">
          <div class="brand">
            <RollpinLogo :size="32" />
            <h1 class="brand-title">rollpin</h1>
          </div>

          <div class="segmented-control" role="tablist" aria-label="Workspace views">
            <button
              role="tab"
              :aria-selected="activeTab === 'services'"
              class="segmented-item"
              :class="{ active: activeTab === 'services' }"
              @click="activeTab = 'services'"
            >
              <span>Overview</span>
              <span class="count-pill">{{ services.length }}</span>
            </button>
            <button
              role="tab"
              :aria-selected="activeTab === 'history'"
              class="segmented-item"
              :class="{ active: activeTab === 'history' }"
              @click="activeTab = 'history'"
            >
              <span>History</span>
              <span class="count-pill">{{ history.length }}</span>
            </button>
          </div>
        </div>

        <div class="topbar-actions">
          <span v-if="overview?.report" class="status-pill" aria-live="polite">
            <span class="glow-dot ok" :class="{ pulsing: scanning }" />
            <span>{{ scanning ? 'Scanning...' : formatRelativeTime(overview.report.scanned_at) }}</span>
          </span>

          <div class="topbar-controls">
            <a href="/metrics" target="_blank" class="btn btn-ghost btn-sm" title="Prometheus /metrics">
              <Icon name="metrics" :size="15" />
              <span>Metrics</span>
            </a>

            <div class="theme-toggle" role="group" aria-label="Color theme">
              <button
                class="theme-btn"
                :class="{ active: theme === 'light' }"
                aria-label="Light theme"
                @click="applyTheme('light')"
              >
                <Icon name="sun" :size="14" />
              </button>
              <button
                class="theme-btn"
                :class="{ active: theme === 'dark' }"
                aria-label="Dark theme"
                @click="applyTheme('dark')"
              >
                <Icon name="moon" :size="14" />
              </button>
            </div>

            <button
              class="btn btn-primary btn-sm"
              :disabled="scanning || needsAuth"
              @click="triggerScan"
            >
              <Icon name="refresh" :size="14" />
              <span>{{ scanning ? 'Scanning' : 'Scan' }}</span>
            </button>
          </div>
        </div>
      </div>
    </header>

    <main class="main-content">
      <section v-if="needsAuth" class="auth-card">
        <div>
          <h2 class="modal-title">API token required</h2>
          <p class="modal-subtitle">
            Sign in with your rollpin Bearer token or forward-auth proxy header.
          </p>
        </div>
        <form class="auth-form" @submit.prevent="submitToken">
          <input
            v-model="tokenInput"
            type="password"
            placeholder="Bearer API token"
            class="input"
            style="flex: 1"
            autocomplete="current-password"
          />
          <button type="submit" class="btn btn-primary">Unlock</button>
        </form>
      </section>

      <template v-else>
        <div v-if="errorBanner" class="callout danger" role="alert">{{ errorBanner }}</div>

        <template v-if="activeTab === 'services'">
          <!-- BoardUI Bento Widget Row -->
          <div class="bento-grid">
            <FleetRingWidget
              :total="severityCounts.total"
              :up-to-date="severityCounts.upToDate"
              :patch="severityCounts.patch"
              :minor="severityCounts.minor"
              :major="severityCounts.major"
              :scanned-at="overview?.report?.scanned_at"
            />
            <StackBarsWidget
              :services="services"
              :selected-stack="selectedStack"
              :verified-count="overview?.rollouts_succeeded ?? 0"
              :rollback-count="overview?.rollouts_rolledback ?? 0"
              :scan-interval="overview?.scan_interval"
              @select-stack="selectedStack = $event"
            />
          </div>

          <!-- BoardUI Pinned Services Data Table Card -->
          <section class="table-card" aria-label="Pinned container services">
            <div class="table-toolbar">
              <div class="table-toolbar-top">
                <div class="table-heading">
                  <span class="table-kicker">
                    {{ selectedStack ? `Stack: ${selectedStack}` : 'All Compose stacks' }}
                  </span>
                  <h2 class="table-title">
                    {{ filteredServices.length }}
                    {{ filteredServices.length === 1 ? 'container' : 'containers' }}
                  </h2>
                </div>

                <button
                  v-if="selectedStack"
                  class="btn btn-sm"
                  @click="selectedStack = ''"
                >
                  Clear stack filter
                </button>
              </div>

              <div class="filter-controls">
                <div class="filter-pills" role="group" aria-label="Filter updates">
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
                  <span class="search-icon"><Icon name="search" :size="14" /></span>
                  <input
                    v-model="search"
                    type="search"
                    class="input search-field"
                    placeholder="Search services..."
                    aria-label="Search services"
                  />
                </div>
              </div>
            </div>

            <div v-if="loading && !overview" class="empty-state">Loading rollpin state...</div>
            <div v-else-if="filteredServices.length === 0" class="empty-state">
              <Icon name="check" :size="24" />
              <div v-if="services.length === 0">
                No scan results yet. Click <strong>Scan</strong> to inspect your Compose stacks.
              </div>
              <div v-else>No containers match the active filter.</div>
            </div>

            <template v-else>
              <div class="table-col-headers" aria-hidden="true">
                <span>Service</span>
                <span>Status</span>
                <span>Pinned version</span>
                <span style="text-align: right">Actions</span>
              </div>

              <div class="service-rows">
                <article
                  v-for="svc in filteredServices"
                  :key="svc.id"
                  class="service-row"
                  :class="{
                    'is-dismissed':
                      svc.has_update && overview?.dismissed?.[svc.id] === svc.candidate_tag,
                  }"
                >
                  <div class="service-grid">
                    <!-- Service identity -->
                    <div class="svc-col-info">
                      <div class="svc-avatar" :class="statusTone(svc)">
                        {{ initials(svc.service) }}
                      </div>
                      <div class="svc-name-block">
                        <div class="svc-name-row">
                          <span class="svc-name">{{ svc.service }}</span>
                          <span class="svc-stack-tag">{{ svc.project }}</span>
                        </div>
                        <span class="svc-repo">
                          {{ svc.registry }}/{{ svc.repository }}
                          <template v-if="svc.coupled_services?.length">
                            · coupled with {{ svc.coupled_services.join(', ') }}
                          </template>
                        </span>
                      </div>
                    </div>

                    <!-- BoardUI Status Pills & Soft Tags -->
                    <div class="svc-col-status">
                      <span class="dot-pill">
                        <span class="glow-dot" :class="statusTone(svc)" />
                        <span>{{ statusText(svc) }}</span>
                      </span>

                      <span
                        v-if="svc.changelog?.has_security_fix"
                        class="soft-tag major"
                        :title="svc.changelog.security_advisories?.join(', ')"
                      >
                        <Icon name="shield" :size="12" />
                        <span>{{ securitySummary(svc) }}</span>
                      </span>

                      <span v-if="svc.changelog?.has_breaking_changes" class="soft-tag minor">
                        <Icon name="alert" :size="12" />
                        <span>Breaking</span>
                      </span>

                      <span v-if="svc.policy !== 'notify'" class="soft-tag violet">
                        {{ svc.policy }}
                      </span>
                    </div>

                    <!-- Pinned Version Transition -->
                    <div class="svc-col-version">
                      <span class="version-pill">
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

                      <button
                        v-if="svc.latest_patch_tag && svc.latest_patch_tag !== svc.candidate_tag"
                        class="patch-link"
                        @click="openApprove(svc, svc.latest_patch_tag)"
                      >
                        Safe patch: {{ svc.latest_patch_tag }}
                      </button>
                    </div>

                    <!-- Row Actions -->
                    <div v-if="svc.has_update" class="svc-col-actions">
                      <button
                        class="btn btn-primary btn-sm"
                        @click="openApprove(svc, svc.candidate_tag)"
                      >
                        Review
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
                          :size="13"
                        />
                      </button>
                      <button class="btn btn-ghost btn-sm" @click="toggleDismiss(svc)">
                        {{ overview?.dismissed?.[svc.id] === svc.candidate_tag ? 'Restore' : 'Skip' }}
                      </button>
                    </div>
                  </div>

                  <div v-if="svc.error" class="service-error">{{ svc.error }}</div>

                  <div v-if="expandedNotes[svc.id] && svc.changelog" class="notes-drawer">
                    <div class="notes-header">
                      <span class="notes-title">Release notes · {{ svc.changelog.repo }}</span>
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

                    <div v-if="svc.changelog.security_advisories?.length" class="advisory-strip">
                      <span
                        v-for="adv in svc.changelog.security_advisories"
                        :key="adv"
                        class="advisory-code"
                      >
                        {{ adv }}
                      </span>
                    </div>

                    <div v-if="svc.changelog.releases?.length" class="release-list">
                      <div v-for="rel in svc.changelog.releases" :key="rel.tag" class="release-item">
                        <div class="release-item-head">
                          <a :href="rel.url" target="_blank" class="release-tag">
                            {{ rel.name || rel.tag }}
                          </a>
                          <span class="release-date">{{ rel.published_at?.slice(0, 10) }}</span>
                        </div>
                        <p v-if="rel.excerpt" class="release-excerpt">{{ rel.excerpt }}</p>
                      </div>
                    </div>
                  </div>
                </article>
              </div>
            </template>
          </section>
        </template>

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

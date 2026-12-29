<script setup lang="ts">
import { ref } from 'vue'
import { extractTag, formatDuration, formatTimestamp, shortDigest } from '../utils/format'
import type { RolloutRecord } from '../types'
import Icon from './Icon.vue'

defineProps<{
  history: RolloutRecord[]
  rollingBackId: string
}>()

const emit = defineEmits<{
  rollback: [record: RolloutRecord]
}>()

const expanded = ref<Record<string, boolean>>({})
const copiedId = ref('')

function toggle(id: string) {
  expanded.value[id] = !expanded.value[id]
}

async function copyLogs(rec: RolloutRecord) {
  if (!rec.captured_logs) return
  try {
    await navigator.clipboard.writeText(rec.captured_logs)
    copiedId.value = rec.id
    setTimeout(() => {
      if (copiedId.value === rec.id) copiedId.value = ''
    }, 1500)
  } catch {
    // Clipboard unavailable in insecure context
  }
}

function outcomeBadgeClass(outcome: string): string {
  switch (outcome) {
    case 'succeeded':
      return 'badge-current'
    case 'rolled_back':
    case 'failed':
      return 'badge-major'
    case 'aborted':
      return 'badge-minor'
    default:
      return 'badge-neutral'
  }
}

function railClass(outcome: string): string {
  switch (outcome) {
    case 'succeeded':
      return 'rail-current'
    case 'rolled_back':
    case 'failed':
      return 'rail-major'
    case 'aborted':
      return 'rail-minor'
    default:
      return ''
  }
}

function outcomeLabel(outcome: string): string {
  switch (outcome) {
    case 'succeeded':
      return 'VERIFIED'
    case 'rolled_back':
      return 'AUTO-ROLLED BACK'
    case 'aborted':
      return 'ABORTED'
    case 'failed':
      return 'FAILED'
    default:
      return outcome.toUpperCase()
  }
}
</script>

<template>
  <div v-if="history.length === 0" class="empty-state">
    <Icon name="layers" :size="24" />
    <div>No rollout or rollback history recorded yet.</div>
  </div>

  <div v-else class="history-list">
    <article
      v-for="rec in history"
      :key="rec.id"
      class="history-row"
      :class="railClass(rec.outcome)"
    >
      <div class="history-top">
        <div class="service-identity">
          <div class="service-name-line">
            <span class="service-name">{{ rec.project }} / {{ rec.service }}</span>
            <span class="tag-badge" :class="outcomeBadgeClass(rec.outcome)">
              <span class="dot" />
              {{ outcomeLabel(rec.outcome) }}
            </span>
            <span v-if="rec.git_commit" class="tag-badge badge-neutral">
              <Icon name="git" :size="12" />
              {{ rec.git_commit }}
            </span>
          </div>

          <div class="version-diff">
            <span class="version-pair">
              <span class="version-from">{{ extractTag(rec.from_image) }}</span>
              <span class="version-arrow"><Icon name="arrow-right" :size="12" /></span>
              <span class="version-to">{{ extractTag(rec.to_image) }}</span>
            </span>
          </div>

          <div class="history-meta">
            <span class="history-meta-item">{{ formatTimestamp(rec.finished_at || rec.started_at) }}</span>
            <span class="history-meta-item">{{ formatDuration(rec.duration_ms) }}</span>
            <span class="history-meta-item">by {{ rec.triggered_by }}</span>
            <span v-if="rec.affected_services?.length > 1" class="history-meta-item">
              <Icon name="layers" :size="12" />
              {{ rec.affected_services.join(', ') }}
            </span>
          </div>
        </div>

        <div class="service-actions">
          <button
            v-if="rec.outcome === 'succeeded'"
            class="btn btn-danger-subtle btn-sm"
            :disabled="rollingBackId === rec.id"
            @click="emit('rollback', rec)"
          >
            <Icon name="rollback" :size="14" />
            <span>{{ rollingBackId === rec.id ? 'Rolling Back...' : 'Roll Back' }}</span>
          </button>
          <button
            class="btn btn-sm"
            :aria-expanded="Boolean(expanded[rec.id])"
            @click="toggle(rec.id)"
          >
            <span>{{ expanded[rec.id] ? 'Hide Details' : 'Details' }}</span>
            <Icon :name="expanded[rec.id] ? 'chevron-up' : 'chevron-down'" :size="14" />
          </button>
        </div>
      </div>

      <div v-if="rec.failure_reason" class="callout danger">
        <strong>Verification failed:</strong>
        <span>{{ rec.failure_reason }}</span>
      </div>

      <div v-if="expanded[rec.id]" class="history-details">
        <div v-if="rec.previous_digest || rec.new_digest" class="digest-row">
          <span v-if="rec.previous_digest">Previous: {{ shortDigest(rec.previous_digest) }}</span>
          <span v-if="rec.new_digest">New: {{ shortDigest(rec.new_digest) }}</span>
        </div>

        <div v-if="rec.checks?.length" class="check-list">
          <div v-for="chk in rec.checks" :key="chk.name" class="check-item">
            <div class="check-left">
              <span class="check-status-icon" :class="chk.passed ? 'pass' : 'fail'">
                <Icon :name="chk.passed ? 'check' : 'x'" :size="14" />
              </span>
              <span class="check-name">{{ chk.name }}</span>
            </div>
            <span class="check-msg">{{ chk.message }} · {{ formatDuration(chk.duration_ms) }}</span>
          </div>
        </div>

        <div v-if="rec.captured_logs" class="terminal-logs">
          <div class="terminal-logs-header">
            <span class="history-meta-item">
              <Icon name="terminal" :size="13" />
              Captured Container Logs
            </span>
            <button class="btn btn-ghost btn-sm" @click="copyLogs(rec)">
              <Icon name="copy" :size="12" />
              <span>{{ copiedId === rec.id ? 'Copied' : 'Copy' }}</span>
            </button>
          </div>
          <pre>{{ rec.captured_logs }}</pre>
        </div>
      </div>
    </article>
  </div>
</template>

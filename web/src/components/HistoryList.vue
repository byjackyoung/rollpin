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
    // Clipboard unavailable
  }
}

function outcomeTone(outcome: string): string {
  switch (outcome) {
    case 'succeeded':
      return 'ok'
    case 'rolled_back':
    case 'failed':
      return 'major'
    case 'aborted':
      return 'minor'
    default:
      return 'muted'
  }
}

function outcomeLabel(outcome: string): string {
  switch (outcome) {
    case 'succeeded':
      return 'Verified'
    case 'rolled_back':
      return 'Auto-rolled back'
    case 'aborted':
      return 'Aborted'
    case 'failed':
      return 'Failed'
    default:
      return outcome
  }
}
</script>

<template>
  <div v-if="history.length === 0" class="widget-shell">
    <div class="empty-state">
      <Icon name="layers" :size="24" />
      <div>No rollout or rollback history recorded yet.</div>
    </div>
  </div>

  <div v-else class="history-stack">
    <article v-for="rec in history" :key="rec.id" class="history-widget">
      <div class="history-top">
        <div class="svc-name-block" style="gap: 8px">
          <div class="svc-name-row">
            <span class="svc-name">{{ rec.service }}</span>
            <span class="svc-stack-tag">{{ rec.project }}</span>
            <span class="soft-tag" :class="outcomeTone(rec.outcome)">
              {{ outcomeLabel(rec.outcome) }}
            </span>
            <span v-if="rec.git_commit" class="soft-tag muted">
              <Icon name="git" :size="12" />
              <span>{{ rec.git_commit }}</span>
            </span>
          </div>

          <div class="version-pill" style="align-self: flex-start">
            <span class="version-from">{{ extractTag(rec.from_image) }}</span>
            <span class="version-arrow"><Icon name="arrow-right" :size="12" /></span>
            <span class="version-to">{{ extractTag(rec.to_image) }}</span>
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

        <div class="svc-col-actions">
          <button
            v-if="rec.outcome === 'succeeded'"
            class="btn btn-danger-soft btn-sm"
            :disabled="rollingBackId === rec.id"
            @click="emit('rollback', rec)"
          >
            <Icon name="rollback" :size="13" />
            <span>{{ rollingBackId === rec.id ? 'Rolling back...' : 'Roll back' }}</span>
          </button>
          <button
            class="btn btn-sm"
            :aria-expanded="Boolean(expanded[rec.id])"
            @click="toggle(rec.id)"
          >
            <span>{{ expanded[rec.id] ? 'Hide checks' : 'Checks & logs' }}</span>
            <Icon :name="expanded[rec.id] ? 'chevron-up' : 'chevron-down'" :size="13" />
          </button>
        </div>
      </div>

      <div v-if="rec.failure_reason" class="callout danger">
        <strong>Verification failed</strong>
        <span>{{ rec.failure_reason }}</span>
      </div>

      <!-- BoardUI Agent-Progress-Style Verification Checklist -->
      <div v-if="expanded[rec.id]" style="display: flex; flex-direction: column; gap: 12px">
        <div v-if="rec.previous_digest || rec.new_digest" class="digest-row">
          <span v-if="rec.previous_digest">Previous: {{ shortDigest(rec.previous_digest) }}</span>
          <span v-if="rec.new_digest">New: {{ shortDigest(rec.new_digest) }}</span>
        </div>

        <div v-if="rec.checks?.length" class="check-card">
          <div v-for="chk in rec.checks" :key="chk.name" class="check-item">
            <div class="check-left">
              <span class="check-circle" :class="chk.passed ? 'pass' : 'fail'">
                <Icon :name="chk.passed ? 'check' : 'x'" :size="12" />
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
              Captured container logs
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

<script setup lang="ts">
import { ref } from 'vue'
import type { RolloutRecord } from '../types'

defineProps<{
  history: RolloutRecord[]
  rollingBackId: string
}>()

const emit = defineEmits<{
  rollback: [record: RolloutRecord]
}>()

const expanded = ref<Record<string, boolean>>({})

function toggle(id: string) {
  expanded.value[id] = !expanded.value[id]
}

function outcomeBadgeClass(outcome: string): string {
  switch (outcome) {
    case 'succeeded':
      return 'badge-ok'
    case 'rolled_back':
    case 'failed':
      return 'badge-major'
    case 'aborted':
      return 'badge-minor'
    default:
      return 'badge-muted'
  }
}

function formatTime(iso: string): string {
  if (!iso) return ''
  return new Date(iso).toLocaleString()
}
</script>

<template>
  <div v-if="history.length === 0" class="empty-state">
    No rollout or rollback history yet. Approve an update or run <code>rollpin apply</code> to see audit records here.
  </div>

  <div v-else class="card-list">
    <div v-for="rec in history" :key="rec.id" class="service-card">
      <div class="card-head">
        <div>
          <div class="service-title">
            <span class="service-name">{{ rec.project }}/{{ rec.service }}</span>
            <span class="badge" :class="outcomeBadgeClass(rec.outcome)">{{ rec.outcome.replace('_', ' ') }}</span>
            <span v-if="rec.git_commit" class="badge badge-muted">git {{ rec.git_commit }}</span>
          </div>
          <div class="version-row">
            <span class="tag-chip">{{ rec.from_image }}</span>
            <span style="color: var(--muted)">→</span>
            <span class="tag-chip new">{{ rec.to_image }}</span>
          </div>
          <div class="card-meta">
            <span>{{ formatTime(rec.finished_at || rec.started_at) }}</span>
            <span>Duration: {{ rec.duration_ms }}ms</span>
            <span>Triggered by: {{ rec.triggered_by }}</span>
            <span v-if="rec.affected_services?.length > 1">
              Services: {{ rec.affected_services.join(', ') }}
            </span>
          </div>
        </div>

        <div class="card-actions">
          <button
            v-if="rec.outcome === 'succeeded'"
            class="btn btn-sm btn-danger"
            :disabled="rollingBackId === rec.id"
            @click="emit('rollback', rec)"
          >
            {{ rollingBackId === rec.id ? 'Rolling Back...' : 'Roll Back' }}
          </button>
          <button class="btn btn-sm" @click="toggle(rec.id)">
            {{ expanded[rec.id] ? 'Hide Details' : 'Details' }}
          </button>
        </div>
      </div>

      <div v-if="rec.failure_reason" style="margin-top: 10px; font-size: 13px; color: #fca5a5">
        <strong>Failure:</strong> {{ rec.failure_reason }}
      </div>

      <div v-if="expanded[rec.id]" style="margin-top: 12px">
        <div v-if="rec.previous_digest || rec.new_digest" class="card-meta" style="font-family: var(--mono)">
          <span v-if="rec.previous_digest">Prev digest: {{ rec.previous_digest.slice(0, 24) }}...</span>
          <span v-if="rec.new_digest">New digest: {{ rec.new_digest.slice(0, 24) }}...</span>
        </div>

        <div v-if="rec.checks?.length" class="check-list">
          <div v-for="chk in rec.checks" :key="chk.name" class="check-item">
            <span>
              <strong :style="{ color: chk.passed ? 'var(--green)' : 'var(--red)' }">
                {{ chk.passed ? 'PASS' : 'FAIL' }}
              </strong>
              · {{ chk.name }} ({{ chk.type }})
            </span>
            <span style="color: var(--muted)">{{ chk.message }} ({{ chk.duration_ms }}ms)</span>
          </div>
        </div>

        <pre v-if="rec.captured_logs" class="logs-pre">{{ rec.captured_logs }}</pre>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { formatInterval } from '../utils/format'
import type { ServiceStatus } from '../types'

const props = defineProps<{
  services: ServiceStatus[]
  selectedStack: string
  verifiedCount: number
  rollbackCount: number
  scanInterval?: string
}>()

const emit = defineEmits<{
  selectStack: [stack: string]
}>()

const outdatedTotal = computed(() => props.services.filter((s) => s.has_update).length)

const stackRows = computed(() => {
  const map = new Map<
    string,
    {
      name: string
      file: string
      total: number
      ok: number
      patch: number
      minor: number
      major: number
      outdated: number
    }
  >()
  for (const svc of props.services) {
    const entry = map.get(svc.project) || {
      name: svc.project,
      file: svc.compose_file?.split('/').pop() || 'compose.yaml',
      total: 0,
      ok: 0,
      patch: 0,
      minor: 0,
      major: 0,
      outdated: 0,
    }
    entry.total++
    if (!svc.has_update) {
      entry.ok++
    } else {
      entry.outdated++
      if (svc.severity === 'major') entry.major++
      else if (svc.severity === 'minor') entry.minor++
      else entry.patch++
    }
    map.set(svc.project, entry)
  }
  return Array.from(map.values())
})

function pct(part: number, total: number): string {
  if (!total) return '0%'
  return `${Math.round((part / total) * 100)}%`
}
</script>

<template>
  <section class="widget-shell widget-col-stacks" aria-label="Stacks and rollout stats">
    <div class="widget-header">
      <div>
        <div class="widget-kicker">Compose stacks</div>
        <h2 class="widget-title">{{ stackRows.length }} monitored stacks</h2>
      </div>
      <span class="widget-chip">Every {{ formatInterval(scanInterval) }}</span>
    </div>

    <!-- 4 BoardUI Nested Mini-Stat Tiles -->
    <div class="stat-tiles">
      <div class="stat-mini">
        <span class="stat-mini-val">{{ services.length }}</span>
        <span class="stat-mini-label">Containers</span>
      </div>
      <div class="stat-mini">
        <span class="stat-mini-val">{{ outdatedTotal }}</span>
        <span class="stat-mini-label">Updates</span>
      </div>
      <div class="stat-mini">
        <span class="stat-mini-val">{{ verifiedCount }}</span>
        <span class="stat-mini-label">Verified</span>
      </div>
      <div class="stat-mini">
        <span class="stat-mini-val">{{ rollbackCount }}</span>
        <span class="stat-mini-label">Rollbacks</span>
      </div>
    </div>

    <!-- Per-Stack Multi-Segment Progress Bars -->
    <div class="stack-bars-card">
      <button
        v-for="row in stackRows"
        :key="row.name"
        class="stack-bar-row"
        :class="{ active: selectedStack === row.name }"
        @click="emit('selectStack', selectedStack === row.name ? '' : row.name)"
      >
        <div class="stack-bar-head">
          <span class="stack-bar-name">
            <span>{{ row.name }}</span>
            <span class="stack-bar-file">{{ row.file }}</span>
          </span>
          <span class="stack-bar-meta">
            {{ row.outdated > 0 ? `${row.outdated} of ${row.total} outdated` : `${row.total} up to date` }}
          </span>
        </div>
        <div class="bar-track" aria-hidden="true">
          <span v-if="row.ok > 0" class="bar-seg ok" :style="{ width: pct(row.ok, row.total) }" />
          <span v-if="row.patch > 0" class="bar-seg patch" :style="{ width: pct(row.patch, row.total) }" />
          <span v-if="row.minor > 0" class="bar-seg minor" :style="{ width: pct(row.minor, row.total) }" />
          <span v-if="row.major > 0" class="bar-seg major" :style="{ width: pct(row.major, row.total) }" />
        </div>
      </button>
    </div>
  </section>
</template>

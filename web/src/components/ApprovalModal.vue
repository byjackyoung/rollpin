<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../api'
import type { PatchPreview, RolloutRecord, ServiceStatus } from '../types'

const props = defineProps<{
  service: ServiceStatus | null
  initialTag: string
}>()

const emit = defineEmits<{
  close: []
  completed: [record: RolloutRecord]
}>()

const selectedTag = ref('')
const skipBackup = ref(false)
const loadingDiff = ref(false)
const running = ref(false)
const diffPreview = ref<PatchPreview | null>(null)
const errorMsg = ref('')
const resultRecord = ref<RolloutRecord | null>(null)

const tagOptions = computed(() => {
  if (!props.service) return []
  const set = new Set<string>()
  if (props.initialTag) set.add(props.initialTag)
  if (props.service.latest_patch_tag) set.add(props.service.latest_patch_tag)
  if (props.service.latest_minor_tag) set.add(props.service.latest_minor_tag)
  if (props.service.latest_major_tag) set.add(props.service.latest_major_tag)
  if (props.service.candidate_tag) set.add(props.service.candidate_tag)
  return Array.from(set)
})

async function loadDiff() {
  if (!props.service || !selectedTag.value) return
  loadingDiff.value = true
  errorMsg.value = ''
  diffPreview.value = null
  try {
    diffPreview.value = await api.previewDiff(props.service.project, props.service.service, selectedTag.value)
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
  } finally {
    loadingDiff.value = false
  }
}

watch(
  () => [props.service, props.initialTag] as const,
  ([svc, tag]) => {
    if (svc) {
      selectedTag.value = tag || svc.candidate_tag || ''
      skipBackup.value = false
      resultRecord.value = null
      errorMsg.value = ''
      void loadDiff()
    }
  },
  { immediate: true },
)

watch(selectedTag, () => {
  if (props.service && selectedTag.value) {
    void loadDiff()
  }
})

async function runRollout(dryRun: boolean) {
  if (!props.service || !selectedTag.value) return
  running.value = true
  errorMsg.value = ''
  try {
    const rec = await api.rollout({
      project: props.service.project,
      service: props.service.service,
      target_tag: selectedTag.value,
      dry_run: dryRun,
      skip_backup: skipBackup.value,
    })
    resultRecord.value = rec
    if (!dryRun) {
      emit('completed', rec)
    }
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : String(err)
  } finally {
    running.value = false
  }
}

function diffLines(diff: string): Array<{ text: string; cls: string }> {
  return diff.split('\n').map((line) => {
    if (line.startsWith('+++') || line.startsWith('---') || line.startsWith('@@')) {
      return { text: line, cls: 'diff-hdr' }
    }
    if (line.startsWith('+')) return { text: line, cls: 'diff-add' }
    if (line.startsWith('-')) return { text: line, cls: 'diff-del' }
    return { text: line, cls: 'diff-ctx' }
  })
}
</script>

<template>
  <div v-if="service" class="modal-backdrop" @click.self="emit('close')">
    <div class="modal">
      <div style="display: flex; justify-content: space-between; align-items: start; gap: 12px">
        <div>
          <h2>Approve Staged Rollout</h2>
          <div style="font-family: var(--mono); font-size: 13px; color: var(--muted)">
            {{ service.id }}
          </div>
        </div>
        <button class="btn btn-sm" @click="emit('close')">Close</button>
      </div>

      <div style="margin-top: 14px; display: flex; flex-wrap: wrap; align-items: center; gap: 10px">
        <span class="tag-chip">{{ service.current_tag || service.current_image }}</span>
        <span style="color: var(--muted)">→</span>
        <select v-model="selectedTag" class="tag-select" :disabled="running">
          <option v-for="t in tagOptions" :key="t" :value="t">{{ t }}</option>
        </select>
        <span v-if="diffPreview && diffPreview.affected_services.length > 1" class="badge badge-policy">
          Coupled: {{ diffPreview.affected_services.join(', ') }}
        </span>
      </div>

      <div v-if="service.changelog?.has_breaking_changes" class="banner banner-error" style="margin-top: 14px; margin-bottom: 0">
        <strong>Breaking changes detected in release notes:</strong>
        <ul style="margin: 6px 0 0; padding-left: 18px">
          <li v-for="(line, i) in service.changelog.breaking_highlights" :key="i">{{ line }}</li>
        </ul>
      </div>

      <div v-if="errorMsg" class="banner banner-error" style="margin-top: 14px; margin-bottom: 0">
        {{ errorMsg }}
      </div>

      <div style="margin-top: 16px">
        <div style="font-size: 12px; color: var(--muted); margin-bottom: 6px; text-transform: uppercase; letter-spacing: 0.04em">
          Exact YAML / .env Diff Preview
        </div>
        <div v-if="loadingDiff" style="font-size: 13px; color: var(--muted)">Computing diff...</div>
        <div v-else-if="diffPreview" class="diff-view">
          <template v-for="f in diffPreview.files" :key="f.path">
            <span v-for="(ln, idx) in diffLines(f.unified_diff)" :key="idx" :class="ln.cls">{{ ln.text }}</span>
          </template>
        </div>
      </div>

      <label style="display: flex; align-items: center; gap: 8px; margin-top: 14px; font-size: 13px; color: var(--muted)">
        <input v-model="skipBackup" type="checkbox" :disabled="running" />
        Skip pre-upgrade backup hook for this rollout
      </label>

      <div v-if="resultRecord" style="margin-top: 16px">
        <div
          class="banner"
          :class="resultRecord.outcome === 'succeeded' || resultRecord.outcome === 'dry_run' ? 'banner-info' : 'banner-error'"
          style="margin-bottom: 8px"
        >
          <strong>Outcome: {{ resultRecord.outcome.toUpperCase() }}</strong>
          <span v-if="resultRecord.duration_ms"> ({{ resultRecord.duration_ms }}ms)</span>
          <div v-if="resultRecord.failure_reason" style="margin-top: 4px">{{ resultRecord.failure_reason }}</div>
          <div v-if="resultRecord.outcome === 'rolled_back'" style="margin-top: 4px">
            Previous pinned tag restored automatically ({{ resultRecord.rollback_verified ? 'verified healthy' : 'verify manually' }}).
          </div>
          <div v-if="resultRecord.git_commit" style="margin-top: 4px">
            Committed to Git: <code>{{ resultRecord.git_commit }}</code>
          </div>
        </div>

        <div v-if="resultRecord.checks?.length" class="check-list">
          <div v-for="chk in resultRecord.checks" :key="chk.name" class="check-item">
            <span>
              <strong>{{ chk.passed ? 'PASS' : 'FAIL' }}</strong> · {{ chk.name }} ({{ chk.type }})
            </span>
            <span style="color: var(--muted)">{{ chk.message }}</span>
          </div>
        </div>

        <pre v-if="resultRecord.captured_logs" class="logs-pre">{{ resultRecord.captured_logs }}</pre>
      </div>

      <div style="display: flex; justify-content: flex-end; gap: 10px; margin-top: 18px; flex-wrap: wrap">
        <button class="btn" :disabled="running || !selectedTag" @click="runRollout(true)">
          {{ running ? 'Running...' : 'Dry Run' }}
        </button>
        <button class="btn btn-primary" :disabled="running || !selectedTag" @click="runRollout(false)">
          {{ running ? 'Rolling Out & Verifying...' : 'Approve & Roll Out' }}
        </button>
      </div>
    </div>
  </div>
</template>

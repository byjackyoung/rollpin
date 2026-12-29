<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api } from '../api'
import { formatDuration } from '../utils/format'
import type { PatchPreview, RolloutRecord, ServiceStatus } from '../types'
import Icon from './Icon.vue'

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
  const options: Array<{ tag: string; label: string }> = []
  const seen = new Set<string>()
  const add = (tag?: string, note?: string) => {
    if (!tag || seen.has(tag)) return
    seen.add(tag)
    options.push({ tag, label: note ? `${tag} (${note})` : tag })
  }
  add(props.initialTag)
  add(props.service.latest_patch_tag, 'safe patch')
  add(props.service.latest_minor_tag, 'minor')
  add(props.service.latest_major_tag, 'major')
  add(props.service.candidate_tag, 'latest')
  return options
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

function onKeyDown(e: KeyboardEvent) {
  if (e.key === 'Escape' && props.service && !running.value) {
    emit('close')
  }
}

onMounted(() => window.addEventListener('keydown', onKeyDown))
onBeforeUnmount(() => window.removeEventListener('keydown', onKeyDown))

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

function diffLines(diff: string): Array<{ text: string; kind: string }> {
  return diff
    .replace(/\n$/, '')
    .split('\n')
    .map((line) => {
      if (line.startsWith('+++') || line.startsWith('---') || line.startsWith('@@')) {
        return { text: line, kind: 'hdr' }
      }
      if (line.startsWith('+')) return { text: line, kind: 'add' }
      if (line.startsWith('-')) return { text: line, kind: 'del' }
      return { text: line, kind: 'ctx' }
    })
}

function shortFileName(fullPath: string): string {
  const parts = fullPath.split('/')
  return parts.slice(-2).join('/')
}
</script>

<template>
  <div
    v-if="service"
    class="modal-backdrop"
    role="dialog"
    aria-modal="true"
    :aria-label="`Approve staged rollout for ${service.id}`"
    @click.self="!running && emit('close')"
  >
    <div class="modal-sheet">
      <div class="modal-header">
        <div>
          <h2 class="modal-title">Approve staged rollout</h2>
          <div class="modal-subtitle">{{ service.project }} / {{ service.service }}</div>
        </div>
        <button
          class="btn btn-ghost btn-icon btn-sm"
          aria-label="Close modal"
          :disabled="running"
          @click="emit('close')"
        >
          <Icon name="x" :size="16" />
        </button>
      </div>

      <div class="modal-body">
        <div class="svc-col-status">
          <div class="version-pill">
            <span class="version-from">{{ service.current_tag || service.current_image }}</span>
            <span class="version-arrow"><Icon name="arrow-right" :size="13" /></span>
            <select
              v-model="selectedTag"
              class="select select-mono"
              style="height: 28px; padding: 0 8px"
              aria-label="Target version tag"
              :disabled="running"
            >
              <option v-for="opt in tagOptions" :key="opt.tag" :value="opt.tag">
                {{ opt.label }}
              </option>
            </select>
          </div>
          <span
            v-if="diffPreview && diffPreview.affected_services.length > 1"
            class="soft-tag violet"
          >
            <Icon name="layers" :size="12" />
            <span>Coupled: {{ diffPreview.affected_services.join(', ') }}</span>
          </span>
        </div>

        <div v-if="service.changelog?.has_breaking_changes" class="callout warning">
          <strong>Breaking changes noted in release notes</strong>
          <ul class="callout-list">
            <li v-for="(line, i) in service.changelog.breaking_highlights" :key="i">{{ line }}</li>
          </ul>
        </div>

        <div v-if="errorMsg" class="callout danger">
          {{ errorMsg }}
        </div>

        <div>
          <span class="field-label">Format-preserving file diff</span>
          <div v-if="loadingDiff" class="callout info">Computing exact YAML diff...</div>
          <div v-else-if="diffPreview" class="diff-frame">
            <template v-for="f in diffPreview.files" :key="f.path">
              <div class="diff-file-header">{{ shortFileName(f.path) }}</div>
              <pre class="diff-code"><span
                v-for="(ln, idx) in diffLines(f.unified_diff)"
                :key="idx"
                class="diff-line"
                :class="ln.kind"
              >{{ ln.text }}</span></pre>
            </template>
          </div>
        </div>

        <label class="checkbox-row">
          <input v-model="skipBackup" type="checkbox" :disabled="running" />
          <span>Skip pre-upgrade backup hook for this rollout</span>
        </label>

        <div v-if="resultRecord" style="display: flex; flex-direction: column; gap: 12px">
          <div
            class="callout"
            :class="
              resultRecord.outcome === 'succeeded'
                ? 'success'
                : resultRecord.outcome === 'dry_run'
                  ? 'info'
                  : 'danger'
            "
          >
            <strong>
              {{
                resultRecord.outcome === 'dry_run'
                  ? 'Dry run passed — no files or containers were modified'
                  : `Outcome: ${resultRecord.outcome.replace('_', ' ')}`
              }}
              ({{ formatDuration(resultRecord.duration_ms) }})
            </strong>
            <span v-if="resultRecord.failure_reason">{{ resultRecord.failure_reason }}</span>
            <span v-if="resultRecord.outcome === 'rolled_back'">
              Previous pin restored automatically ({{
                resultRecord.rollback_verified ? 'verified healthy' : 'verify manually'
              }}).
            </span>
            <span v-if="resultRecord.git_commit">
              Committed to Git: <code>{{ resultRecord.git_commit }}</code>
            </span>
          </div>

          <div v-if="resultRecord.checks?.length" class="check-card">
            <div v-for="chk in resultRecord.checks" :key="chk.name" class="check-item">
              <div class="check-left">
                <span class="check-circle" :class="chk.passed ? 'pass' : 'fail'">
                  <Icon :name="chk.passed ? 'check' : 'x'" :size="12" />
                </span>
                <span class="check-name">{{ chk.name }}</span>
              </div>
              <span class="check-msg">{{ chk.message }}</span>
            </div>
          </div>

          <div v-if="resultRecord.captured_logs" class="terminal-logs">
            <div class="terminal-logs-header">
              <span>Captured container logs</span>
            </div>
            <pre>{{ resultRecord.captured_logs }}</pre>
          </div>
        </div>
      </div>

      <div class="modal-footer">
        <button class="btn" :disabled="running || !selectedTag" @click="runRollout(true)">
          {{ running ? 'Running...' : 'Dry run' }}
        </button>
        <button class="btn btn-primary" :disabled="running || !selectedTag" @click="runRollout(false)">
          {{ running ? 'Rolling out...' : 'Approve & roll out' }}
        </button>
      </div>
    </div>
  </div>
</template>

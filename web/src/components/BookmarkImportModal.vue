<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../api'
import { errorText, toast } from '../composables/useToast'
import type {
  BookmarkFolderNode,
  BookmarkImportResult,
  BookmarkPreview,
} from '../types'
import Modal from './Modal.vue'

/**
 * 浏览器书签 HTML 导入：选文件 → 后端预览（链接/文件夹统计 + 文件夹树）
 * → 选导入模式（紧凑书签/普通卡片）与是否去重 → 导入并展示汇总。
 */
const emit = defineEmits<{ close: []; imported: [] }>()

const MAX_FILE_BYTES = 20 * 1024 * 1024

const fileInput = ref<HTMLInputElement | null>(null)
const file = ref<File | null>(null)
const preview = ref<BookmarkPreview | null>(null)
const previewing = ref(false)
const importing = ref(false)
const error = ref('')
const mode = ref<'compact' | 'card'>('compact')
const dedupe = ref(true)
const result = ref<BookmarkImportResult | null>(null)

interface FlatFolder {
  key: string
  name: string
  path: string
  count: number
  depth: number
}
const flatFolders = computed<FlatFolder[]>(() => {
  const p = preview.value
  if (!p) return []
  if (p.tree?.length) {
    const out: FlatFolder[] = []
    const walk = (nodes: BookmarkFolderNode[], depth: number) => {
      for (const n of nodes) {
        out.push({ key: n.path || n.name, name: n.name, path: n.path, count: n.count, depth })
        if (n.children?.length) walk(n.children, depth + 1)
      }
    }
    walk(p.tree, 0)
    return out
  }
  return (p.folders ?? []).map((f) => ({
    key: f.path,
    name: f.name,
    path: f.path,
    count: f.count,
    depth: Math.max(0, f.path.split('/').filter(Boolean).length - 1),
  }))
})

async function onFile(e: Event) {
  const input = e.target as HTMLInputElement
  const picked = input.files?.[0]
  input.value = ''
  if (!picked) return
  error.value = ''
  result.value = null
  preview.value = null
  file.value = null
  if (picked.size > MAX_FILE_BYTES) {
    error.value = `文件太大（${(picked.size / 1024 / 1024).toFixed(1)} MB），上限 20 MB。请确认导出的是书签 HTML 文件。`
    return
  }
  file.value = picked
  previewing.value = true
  try {
    preview.value = await api.previewBookmarks(picked)
    if (!preview.value.totalLinks) {
      error.value = '这个文件里没有解析到书签链接，请确认是从浏览器导出的书签 HTML（Netscape 格式）。'
    }
  } catch (err) {
    error.value = `预览失败：${errorText(err)}`
    file.value = null
  } finally {
    previewing.value = false
  }
}

async function doImport() {
  if (!file.value || !preview.value || importing.value) return
  importing.value = true
  error.value = ''
  try {
    result.value = await api.importBookmarks(file.value, mode.value, dedupe.value)
    emit('imported')
    toast.success(`已导入 ${result.value.cardsCreated} 个书签`)
  } catch (err) {
    error.value = `导入失败：${errorText(err)}`
  } finally {
    importing.value = false
  }
}

function reset() {
  file.value = null
  preview.value = null
  result.value = null
  error.value = ''
}
</script>

<template>
  <Modal title="导入浏览器书签" wide @close="emit('close')">
    <!-- 导入结果 -->
    <template v-if="result">
      <p style="margin: 0 0 8px">
        导入完成：新建 <strong>{{ result.groupsCreated }}</strong> 个分组、
        <strong>{{ result.cardsCreated }}</strong> 张卡片
        <template v-if="result.skippedDuplicates">
          ，跳过重复 {{ result.skippedDuplicates }} 个
        </template>
        <template v-if="result.skippedInvalid">
          ，跳过无效链接 {{ result.skippedInvalid }} 个
        </template>
        （文件中共 {{ result.totalLinks }} 个链接）。
      </p>
      <p class="faint small" style="margin: 0">
        {{ mode === 'compact' ? '导入的分组已设为紧凑书签展示，可在分组编辑里切换。' : '导入的分组为普通卡片展示，可在分组编辑里切换为紧凑书签。' }}
      </p>
      <div class="modal-foot plain">
        <button class="btn" @click="reset">再导入一个文件</button>
        <button class="btn btn-primary" @click="emit('close')">完成</button>
      </div>
    </template>

    <template v-else>
      <p class="faint small" style="margin: 0 0 14px">
        在浏览器里导出书签为 HTML 文件（Chrome/Edge：书签管理器 → 导出书签；
        Firefox：管理书签 → 导入和备份 → 导出书签到 HTML），再在这里选择该文件。
        每个书签文件夹会变成一个分组。
      </p>

      <div class="pick-row">
        <button class="btn" :disabled="previewing || importing" @click="fileInput?.click()">
          <span v-if="previewing" class="spinner" />
          {{ file ? '换一个文件…' : '选择书签 HTML 文件…' }}
        </button>
        <span v-if="file" class="muted small file-name">{{ file.name }}</span>
        <input
          ref="fileInput"
          type="file"
          accept=".html,.htm,text/html"
          class="hidden-file"
          @change="onFile"
        />
      </div>

      <p v-if="error" class="form-error" style="margin-top: 12px">{{ error }}</p>

      <template v-if="preview && preview.totalLinks">
        <div class="preview-stats">
          <span class="chip">链接 {{ preview.totalLinks }}</span>
          <span class="chip">文件夹 {{ preview.totalFolders }}</span>
          <span v-if="preview.invalidLinks" class="chip amber">
            无效链接 {{ preview.invalidLinks }}（将跳过）
          </span>
        </div>

        <div v-if="flatFolders.length" class="folder-list">
          <div
            v-for="f in flatFolders"
            :key="f.key"
            class="folder-row"
            :style="{ paddingLeft: `${10 + f.depth * 18}px` }"
            :title="f.path"
          >
            <span class="folder-name">📁 {{ f.name }}</span>
            <span class="faint small">{{ f.count }} 个</span>
          </div>
        </div>

        <div class="import-options">
          <div class="field">
            <span>导入方式</span>
            <div class="segmented">
              <button
                type="button"
                :class="{ active: mode === 'compact' }"
                @click="mode = 'compact'"
              >
                紧凑书签
              </button>
              <button type="button" :class="{ active: mode === 'card' }" @click="mode = 'card'">
                普通卡片
              </button>
            </div>
            <div class="field-hint">紧凑书签适合链接多的文件夹；普通卡片与现有卡片一致。</div>
          </div>
          <div class="field">
            <span>跳过重复链接</span>
            <button
              type="button"
              class="switch"
              :class="{ on: dedupe }"
              role="switch"
              :aria-checked="dedupe"
              aria-label="跳过重复链接"
              @click="dedupe = !dedupe"
            />
            <div class="field-hint">与面板已有卡片地址相同的书签不再重复导入。</div>
          </div>
        </div>
      </template>

      <div class="modal-foot">
        <button class="btn" @click="emit('close')">取消</button>
        <button
          class="btn btn-primary"
          :disabled="!preview?.totalLinks || importing || previewing"
          @click="doImport"
        >
          <span v-if="importing" class="spinner" />
          开始导入
        </button>
      </div>
    </template>
  </Modal>
</template>

<style scoped>
.hidden-file {
  display: none;
}
.pick-row {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}
.file-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.preview-stats {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
  margin: 16px 0 10px;
}
.folder-list {
  max-height: 38vh;
  overflow-y: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--surface);
  padding: 6px 0;
}
.folder-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding-top: 5px;
  padding-right: 12px;
  padding-bottom: 5px;
  font-size: 13.5px;
}
.folder-row:hover {
  background: var(--chip-bg);
}
.folder-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.import-options {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: 14px;
  margin-top: 16px;
}
.import-options .field {
  margin-bottom: 0;
}
</style>

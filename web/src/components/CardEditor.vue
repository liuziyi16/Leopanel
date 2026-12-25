<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { errorText, toast } from '../composables/useToast'
import { addressKindLabel, cleanOtherUrls, isImeComposing, normalizeUrl, splitLanOther } from '../utils'
import { widgetApi, type ContainerInfo } from '../widget-api'
import Modal from './Modal.vue'
import NavCard from './NavCard.vue'
import OtherUrlsEditor from './OtherUrlsEditor.vue'
import type {
  Card,
  CardIcon,
  CardIconStyle,
  CardInput,
  CardOpenMode,
  CardSize,
  Group,
  IconifyIcon,
  IpLabel,
} from '../types'

const props = withDefaults(
  defineProps<{
    card: Card | null
    groups: Group[]
    defaultGroupId: number | null
    /** 父级保存中（防重复提交，保存结束/失败后解除） */
    saving?: boolean
  }>(),
  { saving: false },
)
const emit = defineEmits<{
  save: [input: CardInput, id: number | null]
  close: []
  /** 编辑已有卡片时点「删除」；不监听则无效果（设置页等旧用法兼容） */
  remove: [card: Card]
}>()

type IconStyleTab = Exclude<CardIconStyle, ''>

const form = reactive<CardInput>({
  groupId: 0,
  name: '',
  icon: '',
  lanUrl: '',
  wanUrl: '',
  note: '',
  containerName: '',
  size: '1x2',
  iconStyle: 'online',
  customUrl: '',
  otherUrls: [],
  openMode: '',
  healthCheckOff: false,
  ipLabelIds: [],
  labelPort: 0,
  labelScheme: '',
})
const error = ref('')
const submitting = ref(false)
const autoIcon = ref(true)
/** 正在抓图标的来源：'lan' | 'wan' | 'custom' | 'auto' | '' */
const fetchingIcon = ref('')
const uploading = ref(false)
/** 用户面两类地址：局域网（form.lanUrl）+ 其他（域名或 Tailscale，自动打标签）；
 * 旧数据两个「其他」都填时 extraOther 保留第二个，不丢地址。保存时
 * other->wanUrl、extra->customUrl（存储三字段兼容旧备份/MCP）。 */
const otherUrls = ref<string[]>([''])
const fetchingOtherIndex = ref(-1)

/** 三种图标风格各自记住填过的值，切 tab 不丢 */
const iconStash = reactive<Record<IconStyleTab, string>>({
  text: '',
  image: '',
  online: '',
})
const iconTab = computed<IconStyleTab>({
  get: () => (form.iconStyle === '' ? 'online' : form.iconStyle),
  set: (tab) => {
    iconStash[iconTab.value] = form.icon
    form.iconStyle = tab
    form.icon = iconStash[tab]
  },
})

function inferIconTab(card: Card | null): IconStyleTab {
  if (!card) return 'online'
  if (card.iconStyle) return card.iconStyle
  const icon = card.icon.trim()
  if (!icon) return 'online'
  if (icon.startsWith('/api/site-icon') || icon.startsWith('/api/iconify/')) return 'online'
  if (icon.startsWith('/') || /^https?:\/\//i.test(icon)) return 'image'
  return 'text'
}

watch(
  () => props.card,
  (card) => {
    submitting.value = false
    error.value = ''
    autoIcon.value = !card?.icon || card.icon.startsWith('/api/site-icon')
    iconStash.text = ''
    iconStash.image = ''
    iconStash.online = ''
    const tab = inferIconTab(card)
    if (card) {
      Object.assign(form, {
        groupId: card.groupId,
        name: card.name,
        icon: card.icon,
        lanUrl: card.lanUrl,
        wanUrl: card.wanUrl,
        note: card.note,
        containerName: card.containerName ?? '',
        size: card.size || '1x2',
        iconStyle: tab,
        customUrl: card.customUrl ?? '',
        otherUrls: card.otherUrls ?? [],
        openMode: card.openMode ?? '',
        healthCheckOff: card.healthCheckOff ?? false,
        ipLabelIds: [...(card.ipLabelIds ?? [])],
        labelPort: card.labelPort ?? 0,
        labelScheme: card.labelScheme ?? '',
      })
    } else {
      Object.assign(form, {
        groupId: props.defaultGroupId ?? props.groups[0]?.id ?? 0,
        name: '',
        icon: '',
        lanUrl: '',
        wanUrl: '',
        note: '',
        containerName: '',
        size: '1x2' as CardSize,
        iconStyle: tab,
        customUrl: '',
        otherUrls: [],
        openMode: '' as CardOpenMode,
        healthCheckOff: false,
        ipLabelIds: [],
        labelPort: 0,
        labelScheme: '',
      })
    }
    const split = splitLanOther({
      lan: form.lanUrl, wan: form.wanUrl, custom: form.customUrl, others: form.otherUrls,
    })
    form.lanUrl = split.lan
    otherUrls.value = split.others.length ? split.others : ['']
    iconStash[tab] = form.icon
  },
  { immediate: true },
)

/* ---------- 容器列表（绑定下拉 + 预览指标） ---------- */
const containers = ref<ContainerInfo[]>([])
const containersLoaded = ref(false)
const containersAvailable = ref(true)

const ipLabels = ref<IpLabel[]>([])
onMounted(async () => {
  api.listIpLabels().then((l) => (ipLabels.value = l)).catch(() => {})
  try {
    const res = await widgetApi.containers()
    containers.value = res.containers ?? []
    containersAvailable.value = res.available
  } catch {
    containers.value = []
    containersAvailable.value = false
  } finally {
    containersLoaded.value = true
  }
})

function containerStateLabel(state: string): string {
  switch (state) {
    case 'running':
      return '运行中'
    case 'restarting':
      return '重启中'
    case 'paused':
      return '已暂停'
    case 'created':
      return '未启动'
    default:
      return '已停止'
  }
}
const boundContainerMissing = computed(
  () =>
    containersLoaded.value &&
    !!form.containerName &&
    !containers.value.some((c) => c.name === form.containerName),
)
const previewContainer = computed(
  () => containers.value.find((c) => c.name === form.containerName) ?? null,
)

function onContainerChange() {
  if (form.containerName && !form.name.trim()) form.name = form.containerName
}

/* ---------- IP 标签 ---------- */
const boundPorts = computed(() => {
  const c = containers.value.find((x) => x.name === form.containerName)
  const ports = (c?.ports ?? []).filter((p) => p.hostPort > 0).map((p) => p.hostPort)
  return [...new Set(ports)]
})
function toggleIpLabel(id: number) {
  const i = form.ipLabelIds.indexOf(id)
  if (i >= 0) form.ipLabelIds.splice(i, 1)
  else {
    form.ipLabelIds.push(id)
    // 首次勾选自动带端口：已有手写地址的端口 > 绑定容器第一个映射端口
    if (!form.labelPort) {
      const m = form.lanUrl.match(/:(\d{2,5})(\/|$)/)
      form.labelPort = m ? Number(m[1]) : (boundPorts.value[0] ?? 0)
    }
  }
}
const labelPreviewUrls = computed(() =>
  ipLabels.value
    .filter((l) => form.ipLabelIds.includes(l.id))
    .map((l) => `${form.labelScheme || 'http'}://${l.host.includes(':') ? `[${l.host}]` : l.host}${form.labelPort ? `:${form.labelPort}` : ''}`),
)

/* ---------- 实时预览 ---------- */
const previewCard = computed<Card>(() => ({
  id: props.card?.id ?? 0,
  groupId: form.groupId,
  name: form.name.trim() || '未命名卡片',
  icon: form.icon,
  lanUrl: form.lanUrl,
  wanUrl: cleanOtherUrls(otherUrls.value)[0] ?? '',
  note: form.note,
  sort: 0,
  containerName: form.containerName,
  size: form.size,
  iconStyle: form.iconStyle,
  customUrl: cleanOtherUrls(otherUrls.value)[1] ?? '',
  otherUrls: cleanOtherUrls(otherUrls.value),
  openMode: form.openMode,
  healthCheckOff: form.healthCheckOff,
  ipLabelIds: [...form.ipLabelIds],
  labelPort: form.labelPort,
  labelScheme: form.labelScheme,
  labelUrls: labelPreviewUrls.value,
}))

/* ---------- 图标：在线抓取 / 图库 / 上传 ---------- */
async function fetchIconFrom(rawUrl: string, source: string, quiet = false): Promise<boolean> {
  const target = normalizeUrl(rawUrl)
  if (!target) {
    if (!quiet) error.value = '先填写地址，再获取图标'
    return false
  }
  fetchingIcon.value = source
  try {
    const result = await api.fetchSiteIcon(target)
    iconStash.online = result.iconUrl
    form.iconStyle = 'online'
    form.icon = result.iconUrl
    if (!quiet)
      toast.success(result.stale ? '已沿用缓存的站点图标' : '站点图标已获取')
    return true
  } catch (e) {
    if (!quiet) toast.error(`获取站点图标失败：${errorText(e)}`)
    return false
  } finally {
    fetchingIcon.value = ''
  }
}

function fetchIconAuto(quiet = false): Promise<boolean> {
  return fetchIconFrom(form.lanUrl || cleanOtherUrls(otherUrls.value)[0] || '', 'auto', quiet)
}

/** 在线图标 + 自动获取开启时，地址失焦就悄悄抓一次（已有图标不覆盖） */
function onAddressBlur() {
  if (iconTab.value === 'online' && autoIcon.value && !form.icon.trim() && !fetchingIcon.value) {
    void fetchIconAuto(true)
  }
  // 标题还空着时，顺带悄悄抓一次页面标题/描述填充（每地址只试一次）
  if (!form.name.trim()) void fetchSiteMeta(true)
}

/* ---------- 自动填充标题/备注（抓页面 <title> + meta description） ---------- */
const fetchingMeta = ref(false)
const lastAutoMetaUrl = ref('')

async function fetchSiteMeta(quiet = false) {
  const target = normalizeUrl(form.lanUrl || cleanOtherUrls(otherUrls.value)[0] || '')
  if (!target) {
    if (!quiet) error.value = '先填写地址，再自动填充'
    return
  }
  if (fetchingMeta.value) return
  if (quiet && lastAutoMetaUrl.value === target) return
  lastAutoMetaUrl.value = target
  fetchingMeta.value = true
  try {
    const meta = await api.siteMeta(target)
    const filled: string[] = []
    if (meta.title && !form.name.trim()) {
      form.name = meta.title
      filled.push('标题')
    }
    if (meta.description && !form.note.trim()) {
      form.note = meta.description
      filled.push('备注')
    }
    if (!quiet) {
      if (filled.length) toast.success(`已自动填充${filled.join('和')}`)
      else if (meta.title || meta.description)
        toast.info('标题和备注已有内容，未覆盖')
      else toast.info('这个页面没有可抓取的标题/描述')
    }
  } catch (e) {
    if (!quiet) toast.error(`自动填充失败：${errorText(e)}`)
  } finally {
    fetchingMeta.value = false
  }
}

const galleryOpen = ref(false)
const galleryLoading = ref(false)
const galleryIcons = ref<CardIcon[]>([])
const galleryError = ref('')

async function toggleGallery() {
  galleryOpen.value = !galleryOpen.value
  if (!galleryOpen.value || galleryIcons.value.length) return
  galleryLoading.value = true
  galleryError.value = ''
  try {
    const res = await api.listCardIcons()
    galleryIcons.value = res.icons ?? []
  } catch (e) {
    galleryError.value = errorText(e)
  } finally {
    galleryLoading.value = false
  }
}
function pickGalleryIcon(icon: CardIcon) {
  form.icon = icon.url
  iconStash.image = icon.url
}

/* ---------- Iconify 在线图标搜索（后端代理 + 缓存） ---------- */
const iconifyQuery = ref('')
const iconifyLoading = ref(false)
const iconifyResults = ref<IconifyIcon[]>([])
const iconifyError = ref('')
const iconifySearched = ref(false)

async function searchIconify() {
  const q = iconifyQuery.value.trim()
  if (!q || iconifyLoading.value) return
  iconifyLoading.value = true
  iconifyError.value = ''
  try {
    const res = await api.iconifySearch(q)
    iconifyResults.value = res.icons ?? []
    iconifySearched.value = true
  } catch (e) {
    iconifyResults.value = []
    iconifySearched.value = true
    iconifyError.value = errorText(e)
  } finally {
    iconifyLoading.value = false
  }
}
function pickIconifyIcon(icon: IconifyIcon) {
  // 存后端缓存引用：首次预览已缓存到数据目录，之后局域网离线也能显示
  form.icon = icon.url
  iconStash.online = icon.url
  autoIcon.value = false
}

const fileInput = ref<HTMLInputElement | null>(null)
async function onUploadFile(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  uploading.value = true
  try {
    const res = await api.uploadCardIcon(file)
    form.icon = res.iconUrl
    iconStash.image = res.iconUrl
    if (!galleryIcons.value.some((i) => i.url === res.iconUrl))
      galleryIcons.value.unshift({ url: res.iconUrl, name: file.name })
    toast.success('图标已上传')
  } catch (err) {
    toast.error(`上传图标失败：${errorText(err)}`)
  } finally {
    uploading.value = false
  }
}

watch(
  () => props.saving,
  (saving, was) => {
    if (was && !saving) submitting.value = false
  },
)
async function submit() {
  if (submitting.value || props.saving) return
  if (!form.name.trim()) {
    error.value = '请填写标题'
    return
  }
  if (!form.groupId) {
    error.value = '请选择所属分组'
    return
  }
  submitting.value = true
  // 在线图标 + 自动获取开启且还没图标时，保存前抓一次；
  // 抓取失败不阻塞保存，卡片显示时还会自动重试并回落首字母。
  if (iconTab.value === 'online' && autoIcon.value && !form.icon.trim()) {
    await fetchIconAuto(true)
  }
  emit(
    'save',
    {
      groupId: form.groupId,
      name: form.name.trim(),
      icon: form.icon.trim(),
      ...(() => {
        const split = splitLanOther({ lan: form.lanUrl.trim(), others: otherUrls.value })
        return {
          lanUrl: split.lan,
          wanUrl: split.others[0] ?? '',
          customUrl: split.others[1] ?? '',
          otherUrls: split.others,
        }
      })(),
      note: form.note.trim(),
      containerName: form.containerName,
      size: form.size,
      iconStyle: form.iconStyle,
      openMode: form.openMode,
      healthCheckOff: form.healthCheckOff,
      ipLabelIds: [...form.ipLabelIds],
      labelPort: form.labelPort || 0,
      labelScheme: form.labelScheme,
    },
    props.card?.id ?? null,
  )
}

const openModes: { value: CardOpenMode; label: string }[] = [
  { value: '', label: '跟随全局' },
  { value: 'new', label: '新标签页' },
  { value: 'current', label: '当前页' },
  { value: 'window', label: '页内小窗口' },
]
const sizes: { value: CardSize; label: string }[] = [
  { value: '1x1', label: '1x1' },
  { value: '1x2', label: '1x2' },
  { value: '2x2', label: '2x2' },
]
</script>

<template>
  <Modal wide :title="card ? '修改项目' : '添加卡片'" @close="emit('close')">
    <form class="editor" @submit.prevent="submit" @keydown.enter="isImeComposing($event) && $event.preventDefault()">
      <!-- 效果预览 -->
      <div class="preview-area">
        <span class="preview-label">效果预览（仅供参考）</span>
        <div class="preview-stage" :class="`stage-${form.size.replace('x', '-')}`">
          <NavCard
            :card="previewCard"
            :container="previewContainer"
            :container-missing="boundContainerMissing"
            :edit-mode="false"
            :draggable="false"
            :dragging="false"
            :drop-before="false"
            :drop-after="false"
            preview
          />
        </div>
      </div>

      <!-- 尺寸选择 -->
      <div class="size-picker" role="radiogroup" aria-label="卡片尺寸">
        <button
          v-for="s in sizes"
          :key="s.value"
          type="button"
          class="size-option"
          :class="{ active: form.size === s.value }"
          role="radio"
          :aria-checked="form.size === s.value"
          @click="form.size = s.value"
        >
          <span class="size-shape" :class="`shape-${s.value.replace('x', '-')}`" aria-hidden="true" />
          <span class="size-label">{{ s.label }}</span>
        </button>
      </div>

      <h4 class="section-title">基础设置</h4>

      <!-- 图标风格 -->
      <div class="field">
        <span>图标风格</span>
        <div class="segmented icon-style-seg" role="group" aria-label="图标风格">
          <button type="button" :class="{ active: iconTab === 'text' }" @click="iconTab = 'text'">
            文字
          </button>
          <button type="button" :class="{ active: iconTab === 'image' }" @click="iconTab = 'image'">
            图片
          </button>
          <button type="button" :class="{ active: iconTab === 'online' }" @click="iconTab = 'online'">
            在线图标
          </button>
        </div>

        <div v-if="iconTab === 'text'" class="icon-panel">
          <input
            v-model="form.icon"
            maxlength="8"
            placeholder="输入 emoji 或短文字，如 🐳 / DSM"
          />
          <p class="field-hint">显示在图标位置，emoji 或 1–4 个字效果最好。</p>
        </div>

        <div v-else-if="iconTab === 'image'" class="icon-panel">
          <div class="icon-image-row">
            <input v-model="form.icon" placeholder="图像地址，如 /uploads/… 或 https://…" />
            <button type="button" class="btn" :class="{ 'btn-primary': galleryOpen }" @click="toggleGallery">
              图库
            </button>
            <button
              type="button"
              class="btn"
              :disabled="uploading"
              @click="fileInput?.click()"
            >
              <span v-if="uploading" class="spinner" />
              本地上传
            </button>
            <input
              ref="fileInput"
              type="file"
              accept="image/*"
              class="hidden-file"
              @change="onUploadFile"
            />
          </div>
          <div v-if="galleryOpen" class="gallery">
            <p v-if="galleryLoading" class="gallery-empty"><span class="spinner" /> 加载图库…</p>
            <p v-else-if="galleryError" class="gallery-empty">图库加载失败：{{ galleryError }}</p>
            <p v-else-if="!galleryIcons.length" class="gallery-empty">
              图库还是空的，本地上传一张后会出现在这里
            </p>
            <div v-else class="gallery-grid">
              <button
                v-for="icon in galleryIcons"
                :key="icon.url"
                type="button"
                class="gallery-item"
                :class="{ active: form.icon === icon.url }"
                :title="icon.name"
                @click="pickGalleryIcon(icon)"
              >
                <img :src="icon.url" :alt="icon.name" loading="lazy" />
              </button>
            </div>
          </div>
        </div>

        <div v-else class="icon-panel">
          <div class="icon-actions">
            <label class="auto-icon">
              <button
                type="button"
                class="switch"
                :class="{ on: autoIcon }"
                aria-label="自动获取站点图标"
                @click="autoIcon = !autoIcon"
              />
              自动获取站点图标
            </label>
            <button
              type="button"
              class="btn btn-sm"
              :disabled="!!fetchingIcon"
              @click="fetchIconAuto()"
            >
              <span v-if="fetchingIcon === 'auto'" class="spinner" />
              获取站点图标
            </button>
          </div>
          <p class="field-hint">
            从下方地址抓取站点 favicon{{ form.icon ? '，当前已获取' : '，留空也会在显示时自动抓取' }}。
          </p>
          <div class="iconify-search">
            <input
              v-model="iconifyQuery"
              placeholder="或搜 Iconify 在线图标，如 home / server / docker"
              @keydown.enter.prevent="!isImeComposing($event) && searchIconify()"
            />
            <button
              type="button"
              class="btn"
              :disabled="!iconifyQuery.trim() || iconifyLoading"
              @click="searchIconify"
            >
              <span v-if="iconifyLoading" class="spinner" />
              搜索图标
            </button>
          </div>
          <p v-if="iconifyError" class="field-hint iconify-error">
            Iconify 搜索失败：{{ iconifyError }}（面板离线时不可用，已选图标不受影响）
          </p>
          <p
            v-else-if="iconifySearched && !iconifyResults.length && !iconifyLoading"
            class="field-hint"
          >
            没搜到匹配图标，换个英文关键词试试。
          </p>
          <div v-else-if="iconifyResults.length" class="gallery iconify-gallery">
            <div class="gallery-grid">
              <button
                v-for="icon in iconifyResults"
                :key="icon.name"
                type="button"
                class="gallery-item"
                :class="{ active: form.icon === icon.url }"
                :title="icon.name"
                @click="pickIconifyIcon(icon)"
              >
                <img :src="icon.url" :alt="icon.name" loading="lazy" />
              </button>
            </div>
          </div>
        </div>
      </div>

      <!-- 容器绑定 + 标题 -->
      <div class="form-row">
        <label class="field">
          <span>容器</span>
          <select v-model="form.containerName" @change="onContainerChange">
            <option value="">未绑定</option>
            <option
              v-if="boundContainerMissing"
              :value="form.containerName"
            >
              {{ form.containerName }}（未找到）
            </option>
            <option v-for="c in containers" :key="c.id" :value="c.name">
              {{ c.name }}（{{ containerStateLabel(c.state) }}）
            </option>
          </select>
          <p v-if="containersLoaded && !containersAvailable" class="field-hint">
            docker.sock 未挂载，无法读取容器列表
          </p>
          <p v-else-if="!containersLoaded" class="field-hint">正在读取容器列表…</p>
          <p v-else-if="!containers.length" class="field-hint">未发现容器</p>
        </label>
        <label class="field">
          <span>标题</span>
          <input v-model="form.name" placeholder="如：群晖 DSM" autofocus />
        </label>
      </div>

      <div class="field meta-fill-row">
        <button
          type="button"
          class="btn btn-sm"
          :disabled="fetchingMeta || !(form.lanUrl.trim() || cleanOtherUrls(otherUrls).length)"
          @click="fetchSiteMeta()"
        >
          <span v-if="fetchingMeta" class="spinner" />
          从地址自动填充标题/备注
        </button>
        <span class="field-hint meta-fill-hint">
          抓页面标题与描述，只填空着的字段，不覆盖已写内容。
        </span>
      </div>

      <!-- 两类地址：局域网 + 其他（域名/Tailscale 自动判断打标签），各带获取图标 -->
      <div class="field">
        <span>局域网地址
          <span v-if="addressKindLabel(form.lanUrl)" class="chip addr-kind">{{ addressKindLabel(form.lanUrl) }}</span>
        </span>
        <div class="address-row">
          <input v-model="form.lanUrl" placeholder="http://192.168.1.10:5000" @blur="onAddressBlur" />
          <button type="button" class="btn address-fetch" :disabled="!form.lanUrl.trim() || !!fetchingIcon" @click="fetchIconFrom(form.lanUrl, 'lan')">
            <span v-if="fetchingIcon === 'lan'" class="spinner" />获取图标
          </button>
        </div>
      </div>
      <OtherUrlsEditor
        v-model="otherUrls"
        fetchable
        :fetching-index="fetchingOtherIndex"
        @blur="onAddressBlur"
        @fetch="(url, i) => { fetchingOtherIndex = i; fetchIconFrom(url, 'other').finally(() => (fetchingOtherIndex = -1)) }"
      />
      <p class="field-hint">
        地址只分局域网和其他：其他可填多个（域名、Tailscale、备用域名），系统自动判断并打标签，
        同类按排列顺序优先。内网模式用局域网地址，外网模式用其他地址（域名优先于 Tailscale），
        自动模式经 Tailscale 访问时优先 Tailscale 地址。
      </p>

      <!-- IP 标签：勾选设置里维护的名称+IP，与端口组合生成地址 -->
      <div class="field">
        <span>IP 标签</span>
        <div v-if="ipLabels.length" class="ip-label-chips">
          <button
            v-for="l in ipLabels"
            :key="l.id"
            type="button"
            class="ip-label-chip"
            :class="{ active: form.ipLabelIds.includes(l.id) }"
            :aria-pressed="form.ipLabelIds.includes(l.id)"
            @click="toggleIpLabel(l.id)"
          >
            {{ form.ipLabelIds.includes(l.id) ? '✓ ' : '' }}{{ l.name }} · {{ l.host }}
          </button>
        </div>
        <p v-else class="field-hint">还没有 IP 标签，先到「设置 → IP 标签」添加（如 LAN=192.168.110.33、Tailscale=100.68.2.33），容器卡勾选即可，不必每张手写 IP。</p>
        <div v-if="form.ipLabelIds.length" class="ip-label-port-row">
          <select v-model="form.labelScheme" aria-label="标签地址协议">
            <option value="">http</option>
            <option value="https">https</option>
          </select>
          <input
            v-model.number="form.labelPort"
            type="number"
            min="0"
            max="65535"
            placeholder="端口（0=不带）"
            aria-label="标签地址端口"
          />
          <select
            v-if="boundPorts.length"
            aria-label="自动获取端口"
            @change="form.labelPort = Number(($event.target as HTMLSelectElement).value)"
          >
            <option value="">自动端口…</option>
            <option v-for="p in boundPorts" :key="p" :value="p">{{ p }}</option>
          </select>
        </div>
        <p v-if="labelPreviewUrls.length" class="field-hint">
          生成地址：{{ labelPreviewUrls.join('、') }}（按值自动分类，内/外/自动照常选；标签改 IP 后自动跟随）
        </p>
      </div>

      <div class="form-row">
        <label class="field">
          <span>所属分组</span>
          <select v-model.number="form.groupId">
            <option v-for="g in groups" :key="g.id" :value="g.id">{{ g.name }}</option>
          </select>
        </label>
        <label class="field">
          <span>备注</span>
          <input v-model="form.note" placeholder="卡片下方小字，可空" />
        </label>
      </div>

      <div class="field">
        <span>打开方式</span>
        <div class="segmented icon-style-seg" role="group" aria-label="打开方式">
          <button
            v-for="m in openModes"
            :key="m.value"
            type="button"
            :class="{ active: form.openMode === m.value }"
            @click="form.openMode = m.value"
          >
            {{ m.label }}
          </button>
        </div>
        <p class="field-hint">
          跟随全局 = 用「设置 → 首页与搜索」的默认打开方式；页内小窗口在面板内嵌打开，部分站点禁止嵌入时可一键转新标签页。
        </p>
      </div>

      <div class="field">
        <span>健康状态点</span>
        <label class="auto-icon">
          <button
            type="button"
            class="switch"
            :class="{ on: !form.healthCheckOff }"
            aria-label="健康状态点探测"
            @click="form.healthCheckOff = !form.healthCheckOff"
          />
          {{ form.healthCheckOff ? '已关闭' : '开启' }}
        </label>
        <p class="field-hint">
          后端定期探测这张卡的地址（优先内网），卡片右上角绿点=在线、红点=无法访问，悬停看响应时间。绑定容器的卡显示容器状态点、不做探测；全局开关在「设置 → 首页与搜索」。
        </p>
      </div>

      <p v-if="error" class="form-error">{{ error }}</p>
      <div class="modal-foot editor-foot">
        <button
          v-if="card"
          type="button"
          class="btn btn-danger foot-delete"
          @click="emit('remove', card)"
        >
          删除
        </button>
        <button type="button" class="btn" @click="emit('close')">取消</button>
        <button type="submit" class="btn btn-primary" :disabled="submitting || saving">
          <span v-if="submitting || saving" class="spinner" />
          保存
        </button>
      </div>
    </form>
  </Modal>
</template>

<style scoped>
.editor {
  max-width: 680px;
  margin: 0 auto;
}

/* 预览 */
.preview-area {
  position: relative;
  border-radius: var(--radius);
  border: 1px solid var(--border);
  background:
    radial-gradient(420px 180px at 80% -20%, rgba(245, 158, 11, 0.22), transparent 60%),
    radial-gradient(380px 200px at 10% 110%, rgba(59, 130, 246, 0.18), transparent 55%),
    var(--chip-bg);
  padding: 30px 16px 24px;
  display: flex;
  justify-content: center;
}
.preview-label {
  position: absolute;
  top: 9px;
  right: 12px;
  font-size: 12px;
  color: var(--text-2);
}
.preview-stage {
  display: grid;
  grid-auto-rows: 80px;
  gap: 14px;
}
.preview-stage.stage-1-1 {
  grid-template-columns: 116px;
}
.preview-stage.stage-1-2,
.preview-stage.stage-2-2 {
  grid-template-columns: repeat(2, 116px);
}
.preview-stage :deep(.nav-card) {
  cursor: default;
}
.preview-stage :deep(.nav-card:hover) {
  transform: none;
}

/* 尺寸选择 */
.size-picker {
  display: flex;
  justify-content: center;
  gap: 18px;
  margin: 16px 0 4px;
}
.size-option {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  border: 1px solid transparent;
  background: transparent;
  border-radius: 12px;
  padding: 8px 12px 6px;
  color: var(--text-2);
}
.size-option:hover {
  background: var(--chip-bg);
}
.size-option.active {
  border-color: var(--accent);
  color: var(--text);
}
.size-shape {
  display: block;
  border: 2px solid currentColor;
  border-radius: 5px;
  opacity: 0.75;
}
.shape-1-1 {
  width: 22px;
  height: 22px;
}
.shape-1-2 {
  width: 40px;
  height: 22px;
}
.shape-2-2 {
  width: 34px;
  height: 34px;
}
.size-label {
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.section-title {
  margin: 18px 0 14px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--border);
  font-size: 15px;
  font-weight: 650;
}

.icon-style-seg {
  margin-bottom: 10px;
}
.icon-style-seg button {
  padding: 5px 18px;
}
.icon-panel {
  min-height: 40px;
}
.icon-image-row {
  display: flex;
  gap: 8px;
}
.icon-image-row input {
  flex: 1;
  min-width: 0;
}
.hidden-file {
  display: none;
}
.gallery {
  margin-top: 10px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  padding: 10px;
  background: var(--chip-bg);
}
.gallery-empty {
  margin: 4px 2px;
  font-size: 13px;
  color: var(--text-3);
}
.gallery-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(52px, 1fr));
  gap: 8px;
  max-height: 220px;
  overflow-y: auto;
}
.gallery-item {
  aspect-ratio: 1;
  border: 2px solid transparent;
  border-radius: 10px;
  background: var(--surface-solid);
  padding: 6px;
  display: flex;
  align-items: center;
  justify-content: center;
}
.gallery-item:hover {
  border-color: var(--border-strong);
}
.gallery-item.active {
  border-color: var(--accent);
}
.gallery-item img {
  max-width: 100%;
  max-height: 100%;
  object-fit: contain;
}
.icon-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
.auto-icon {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  color: var(--text-2);
}

.iconify-search {
  display: flex;
  gap: 8px;
  margin-top: 10px;
}
.iconify-search input {
  flex: 1;
  min-width: 0;
}
.iconify-error {
  color: var(--red);
}
.iconify-gallery {
  margin-top: 10px;
}

.meta-fill-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.meta-fill-hint {
  margin: 0;
}
.address-row {
  display: flex;
}
.address-row input {
  flex: 1;
  min-width: 0;
  border-radius: var(--radius-sm) 0 0 var(--radius-sm);
}
.addr-kind { margin-left: 6px; vertical-align: 1px; }
.link-btn { border: none; background: none; color: var(--accent); cursor: pointer; padding: 0; font-size: inherit; }
.address-fetch {
  flex: none;
  border-radius: 0 var(--radius-sm) var(--radius-sm) 0;
  border-left: none;
}

.editor-foot {
  align-items: center;
}
.foot-delete {
  margin-right: auto;
}

@media (max-width: 720px) {
  .preview-stage.stage-1-2,
  .preview-stage.stage-2-2 {
    grid-template-columns: repeat(2, minmax(0, 116px));
    width: 100%;
    max-width: 246px;
  }
  .icon-image-row {
    flex-wrap: wrap;
  }
  .icon-image-row input {
    flex-basis: 100%;
  }
  .icon-image-row .btn {
    flex: 1;
    min-height: 40px;
  }
  .icon-style-seg {
    display: flex;
    width: 100%;
  }
  .icon-style-seg button {
    flex: 1;
    min-height: 38px;
  }
  .editor-foot .btn {
    min-height: 42px;
    padding-left: 18px;
    padding-right: 18px;
  }
}
.ip-label-chips { display: flex; flex-wrap: wrap; gap: 8px; }
.ip-label-chip {
  min-height: 36px; padding: 6px 12px; border-radius: 999px;
  border: 1px solid var(--border); background: var(--surface);
  color: var(--text-2); cursor: pointer; font-size: 13px;
}
.ip-label-chip.active { border-color: var(--accent); color: var(--accent); font-weight: 600; }
.ip-label-port-row { display: flex; gap: 8px; margin-top: 8px; flex-wrap: wrap; }
.ip-label-port-row input { width: 140px; }
@media (max-width: 720px) {
  .ip-label-chip { min-height: 40px; }
  .ip-label-port-row input { flex: 1; min-width: 110px; }
}
</style>

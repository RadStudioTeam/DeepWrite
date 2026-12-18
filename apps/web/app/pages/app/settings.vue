<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  Check,
  CircleAlert,
  Clock,
  KeyRound,
  Lock,
  Mail,
  Pencil,
  Plus,
  RotateCw,
  ShieldCheck,
  Trash,
  User,
  UserPlus,
  Users,
} from 'lucide-vue-next'
import type { AuditLog, AuditLogListResult, Member, MembersResult, Space } from '~/types/api'
import { toApiError } from '~/utils/http'
import {
  auditActionLabel,
  auditActionTone,
  displayName,
  formatBytes,
  formatDate,
  formatDateShort,
  formatNumber,
  formatRelative,
  formatTimestamp,
  formatTokens,
  initialsOf,
  planLabel,
  providerLabel,
  roleLabel,
  spaceKindLabel,
} from '~/utils/format'

useHead({ title: '设置' })

const auth = useAuth()
const api = useApi()
const runtime = useRuntimeMeta()
const toast = useToast()
const route = useRoute()
const router = useRouter()

const activeSpace = computed(() => auth.activeSpace)
const activeRole = computed(() => activeSpace.value?.role || 'member')
const canManage = computed(() => activeRole.value === 'owner' || activeRole.value === 'admin')
const isOwner = computed(() => activeRole.value === 'owner')
const isTeamSpace = computed(() => activeSpace.value?.kind === 'team')
const canViewAudit = computed(() => canManage.value)

/* ============================== Profile ============================== */
const nameInput = ref(auth.user?.name || '')
const savingProfile = ref(false)
const profileError = ref('')

const profileInitials = computed(() => initialsOf(auth.user?.name, auth.user?.email))
const profileName = computed(() => displayName(auth.user))
const profileDirty = computed(() => nameInput.value.trim() !== (auth.user?.name || '').trim())
const canSaveProfile = computed(
  () => profileDirty.value && nameInput.value.trim().length > 0 && !savingProfile.value,
)

watch(
  () => auth.user?.name,
  (next) => {
    if (!savingProfile.value) nameInput.value = next || ''
  },
)

async function saveProfile(): Promise<void> {
  if (savingProfile.value) return
  const name = nameInput.value.trim()
  profileError.value = ''
  if (!name) {
    profileError.value = '显示名称不能为空，请输入你希望被称呼的名字。'
    return
  }
  if (name.length > 40) {
    profileError.value = '显示名称最多 40 个字符。'
    return
  }
  savingProfile.value = true
  try {
    await auth.updateProfile(name)
    nameInput.value = auth.user?.name || name
    toast.success('资料已更新', '新的称呼会显示在工作台问候与成员列表中。')
  } catch (err) {
    profileError.value = toApiError(err).message
  } finally {
    savingProfile.value = false
  }
}

/* ============================== Spaces ============================== */
const switchingId = ref<string | null>(null)

async function handleSwitch(space: Space): Promise<void> {
  if (switchingId.value || String(space.id) === String(auth.activeSpaceId)) return
  switchingId.value = String(space.id)
  try {
    await auth.switchSpace(space.id)
  } catch {
    // Toast + error handling lives in the auth store; keep the list interactive.
  } finally {
    switchingId.value = null
  }
}

/* ---- Create team space ---- */
const createOpen = ref(false)
const createName = ref('')
const createError = ref('')
const creating = ref(false)

function openCreateSpace(): void {
  createName.value = ''
  createError.value = ''
  createOpen.value = true
}

async function submitCreateSpace(): Promise<void> {
  if (creating.value) return
  const name = createName.value.trim()
  createError.value = ''
  if (!name) {
    createError.value = '请输入空间名称，例如「数字人文课题组」。'
    return
  }
  if (name.length > 40) {
    createError.value = '空间名称最多 40 个字符。'
    return
  }
  creating.value = true
  try {
    const space = await api.post<Space>('/spaces', { name }, { silent: true })
    await auth.reload()
    // Defensive: if the reload raced with another tab, make sure the new space is listed.
    const ensured = auth.spaces.find((item) => String(item.id) === String(space?.id))
    if (!ensured && space && space.id != null) {
      auth.spaces.push(space)
    }
    const target = ensured || space
    if (target && target.id != null) {
      await auth.switchSpace(target.id, { silent: true })
    }
    createOpen.value = false
    toast.success('团队空间已创建', `已切换到「${target?.name || name}」，现在可以邀请成员加入。`)
  } catch (err) {
    createError.value = toApiError(err).message
  } finally {
    creating.value = false
  }
}

/* ---- Rename space ---- */
const renameOpen = ref(false)
const renameTarget = ref<Space | null>(null)
const renameName = ref('')
const renameError = ref('')
const renaming = ref(false)

function openRename(space: Space): void {
  if (space.role !== 'owner' && space.role !== 'admin') return
  if (String(space.id) !== String(auth.activeSpaceId)) return
  renameTarget.value = space
  renameName.value = space.name
  renameError.value = ''
  renameOpen.value = true
}

async function submitRename(): Promise<void> {
  if (renaming.value || !renameTarget.value) return
  const name = renameName.value.trim()
  renameError.value = ''
  if (!name) {
    renameError.value = '请输入新的空间名称。'
    return
  }
  if (name.length > 40) {
    renameError.value = '空间名称最多 40 个字符。'
    return
  }
  if (name === renameTarget.value.name) {
    renameOpen.value = false
    return
  }
  renaming.value = true
  try {
    await api.patch<Space>(
      `/spaces/${encodeURIComponent(String(renameTarget.value.id))}`,
      { name },
      { silent: true },
    )
    await auth.reload()
    renameOpen.value = false
    toast.success('空间名称已更新', `空间现已更名为「${name}」。`)
    void loadAudit()
  } catch (err) {
    renameError.value = toApiError(err).message
  } finally {
    renaming.value = false
  }
}

/* ============================== Members ============================== */
const members = ref<Member[]>([])
const membersTotal = ref(0)
const membersLoading = ref(false)
const membersError = ref('')
let membersSeq = 0

const membersCount = computed(() => members.value.length || membersTotal.value)

async function loadMembers(): Promise<void> {
  const space = activeSpace.value
  if (!space || space.kind !== 'team') {
    membersSeq++
    members.value = []
    membersTotal.value = 0
    membersError.value = ''
    membersLoading.value = false
    return
  }
  const seq = ++membersSeq
  membersLoading.value = true
  membersError.value = ''
  try {
    const data = await api.get<MembersResult>(
      `/spaces/${encodeURIComponent(String(space.id))}/members`,
      { silent: true },
    )
    if (seq !== membersSeq) return
    members.value = data?.items ?? []
    membersTotal.value = Number(data?.total ?? members.value.length)
  } catch (err) {
    if (seq !== membersSeq) return
    members.value = []
    membersTotal.value = 0
    membersError.value = toApiError(err).message
  } finally {
    if (seq === membersSeq) membersLoading.value = false
  }
}

function isSelf(member: Member): boolean {
  return String(member.user_id) === String(auth.user?.id)
}

function memberName(member: Member): string {
  return member.name || member.email || '未命名成员'
}

/** Only the owner can change roles, and never their own/owner's role. */
function canEditRole(member: Member): boolean {
  return isOwner.value && member.role !== 'owner' && !isSelf(member)
}

/** Owner can remove anyone except themselves; admins can remove members only. */
function canRemoveMember(member: Member): boolean {
  if (!canManage.value) return false
  if (member.role === 'owner') return false
  if (isSelf(member)) return false
  if (activeRole.value === 'admin') return member.role === 'member'
  return true
}

const rolePending = ref<string | null>(null)

async function onRoleChange(member: Member, event: Event): Promise<void> {
  const select = event.target as HTMLSelectElement
  const role = select.value as 'member' | 'admin'
  if (rolePending.value || role === member.role) return
  const space = activeSpace.value
  if (!space) return
  rolePending.value = String(member.user_id)
  try {
    await api.patch(
      `/spaces/${encodeURIComponent(String(space.id))}/members/${encodeURIComponent(String(member.user_id))}`,
      { role },
    )
    toast.success('成员角色已更新', `${memberName(member)} 现在是${roleLabel(role)}。`)
  } catch {
    // api.patch already surfaced the error toast.
  } finally {
    rolePending.value = null
    await loadMembers()
    void loadAudit()
  }
}

/* ---- Add member ---- */
const addOpen = ref(false)
const addEmail = ref('')
const addRole = ref<'member' | 'admin'>('member')
const addError = ref('')
const adding = ref(false)
const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]{2,}$/

const addRoleOptions = computed(() =>
  isOwner.value
    ? [
        { value: 'member', label: '成员' },
        { value: 'admin', label: '管理员' },
      ]
    : [{ value: 'member', label: '成员' }],
)

function openAddMember(): void {
  addEmail.value = ''
  addRole.value = 'member'
  addError.value = ''
  addOpen.value = true
}

async function submitAddMember(): Promise<void> {
  if (adding.value) return
  const space = activeSpace.value
  if (!space) return
  const email = addEmail.value.trim().toLowerCase()
  addError.value = ''
  if (!EMAIL_RE.test(email)) {
    addError.value = '请输入有效的邮箱地址，例如 colleague@university.edu。'
    return
  }
  if (!isOwner.value) addRole.value = 'member'
  adding.value = true
  try {
    await api.post(
      `/spaces/${encodeURIComponent(String(space.id))}/members`,
      { email, role: isOwner.value ? addRole.value : 'member' },
      { silent: true },
    )
    addOpen.value = false
    toast.success('已添加成员', `${email} 已加入「${space.name}」，角色为${roleLabel(isOwner.value ? addRole.value : 'member')}。`)
    await loadMembers()
    void loadAudit()
  } catch (err) {
    addError.value = toApiError(err).message
  } finally {
    adding.value = false
  }
}

/* ---- Remove member ---- */
const removeOpen = ref(false)
const removeTarget = ref<Member | null>(null)
const removing = ref(false)

function askRemove(member: Member): void {
  if (!canRemoveMember(member)) return
  removeTarget.value = member
  removeOpen.value = true
}

async function confirmRemove(): Promise<void> {
  if (removing.value || !removeTarget.value) return
  const space = activeSpace.value
  if (!space) return
  const target = removeTarget.value
  removing.value = true
  try {
    await api.delete(
      `/spaces/${encodeURIComponent(String(space.id))}/members/${encodeURIComponent(String(target.user_id))}`,
    )
    removeOpen.value = false
    toast.success('成员已移除', `${memberName(target)} 已离开「${space.name}」。`)
    await loadMembers()
    void loadAudit()
  } catch {
    // Error toast from api.delete; keep the dialog open so the admin can retry or cancel.
  } finally {
    removing.value = false
  }
}

const removeDescription = computed(() => {
  const target = removeTarget.value
  const space = activeSpace.value
  if (!target || !space) return ''
  return `确定将 ${memberName(target)}（${target.email}）移出「${space.name}」吗？移除后对方将无法访问该空间的数据；已创建的文档、知识库与运行记录仍会保留。`
})

/* ============================== Audit ============================== */
const auditLogs = ref<AuditLog[]>([])
const auditTotal = ref(0)
const auditLoading = ref(false)
const auditError = ref('')
const auditForbidden = ref(false)
let auditSeq = 0

async function loadAudit(): Promise<void> {
  if (!canViewAudit.value) {
    auditSeq++
    auditLogs.value = []
    auditTotal.value = 0
    auditError.value = ''
    auditForbidden.value = false
    auditLoading.value = false
    return
  }
  const seq = ++auditSeq
  auditLoading.value = true
  auditError.value = ''
  auditForbidden.value = false
  try {
    const data = await api.get<AuditLogListResult>('/audit-logs', {
      query: { limit: 8, offset: 0 },
      silent: true,
    })
    if (seq !== auditSeq) return
    auditLogs.value = data?.items ?? []
    auditTotal.value = Number(data?.total ?? auditLogs.value.length)
  } catch (err) {
    if (seq !== auditSeq) return
    const apiError = toApiError(err)
    auditLogs.value = []
    auditTotal.value = 0
    if (apiError.status === 403 || apiError.code === 'forbidden') {
      auditForbidden.value = true
    } else {
      auditError.value = apiError.message
    }
  } finally {
    if (seq === auditSeq) auditLoading.value = false
  }
}

const RESOURCE_LABELS: Record<string, string> = {
  document: '文档',
  kb: '知识库',
  knowledge_base: '知识库',
  source: '知识来源',
  space: '空间',
  member: '成员',
  user: '用户',
  conversation: '对话',
  run: '运行',
  auth: '会话',
}

function auditResource(log: AuditLog): string {
  const type = log.resource_type ? RESOURCE_LABELS[log.resource_type] || log.resource_type : ''
  const id = log.resource_id ? String(log.resource_id).slice(0, 8) : ''
  if (!type && !id) return ''
  return id ? `${type || '资源'} #${id}` : type
}

/* ============================== Runtime meta ============================== */
function envLabel(environment: string | null | undefined): string {
  switch ((environment || '').toLowerCase()) {
    case 'production':
      return '生产环境'
    case 'development':
      return '开发环境'
    case 'staging':
      return '预发布环境'
    case 'test':
      return '测试环境'
    default:
      return environment || '未知环境'
  }
}

interface LimitItem {
  label: string
  value: string
}

const limitsList = computed<LimitItem[]>(() => {
  const limits = runtime.state.meta?.limits as Record<string, unknown> | undefined
  if (!limits || typeof limits !== 'object') return []
  const items: LimitItem[] = []
  const readNumber = (key: string): number | null => {
    const value = limits[key]
    return typeof value === 'number' && Number.isFinite(value) ? value : null
  }
  const monthly = readNumber('monthly_tokens')
  if (monthly != null) items.push({ label: '每月 token 额度', value: `${formatTokens(monthly)} tokens` })
  const documents = readNumber('documents')
  if (documents != null) items.push({ label: '文档数量', value: `${formatNumber(documents)} 篇` })
  const knowledgeBases = readNumber('knowledge_bases')
  if (knowledgeBases != null) items.push({ label: '知识库数量', value: `${formatNumber(knowledgeBases)} 个` })
  const sourcesPerKb = readNumber('sources_per_kb')
  if (sourcesPerKb != null) items.push({ label: '单个知识库来源', value: `${formatNumber(sourcesPerKb)} 条` })
  const uploadBytes = readNumber('upload_bytes') ?? readNumber('max_upload_bytes')
  if (uploadBytes != null) items.push({ label: '单文件上传上限', value: formatBytes(uploadBytes) })
  const concurrent = readNumber('concurrent_generations')
  if (concurrent != null) items.push({ label: '并发 AI 生成', value: `${formatNumber(concurrent)} 个` })
  const aiRate = readNumber('ai_rate_per_minute')
  if (aiRate != null) items.push({ label: 'AI 请求频率', value: `${formatNumber(aiRate)} 次 / 分钟` })
  const spaces = readNumber('spaces')
  if (spaces != null) items.push({ label: '空间数量上限', value: `${formatNumber(spaces)} 个` })
  return items
})

function retryMeta(): void {
  void runtime.loadMeta(true)
}

/* ============================== Lifecycle ============================== */
watch(
  () => auth.activeSpaceId,
  (next, prev) => {
    if (next == null || String(next) === String(prev)) return
    addOpen.value = false
    removeOpen.value = false
    removeTarget.value = null
    renameOpen.value = false
    void loadMembers()
    void loadAudit()
  },
)

// Deep link from the space switcher: /app/settings?newSpace=1 opens the create dialog.
watch(
  () => route.query.newSpace,
  (value) => {
    if (value !== '1') return
    openCreateSpace()
    const query = { ...route.query }
    delete query.newSpace
    void router.replace({ path: '/app/settings', query })
  },
  { immediate: true },
)

onMounted(() => {
  if (!runtime.state.loaded) void runtime.loadMeta()
  void loadMembers()
  void loadAudit()
})
</script>

<template>
  <div class="page settings-page">
    <header class="settings-head">
      <p class="eyebrow">设置 · Settings</p>
      <h1 class="settings-head__title">空间、成员与运行环境<span class="settings-head__period">。</span></h1>
      <p class="settings-head__sub">
        管理个人资料，切换或创建空间，邀请团队成员并分配角色；同时查看当前运行环境、配额限制与最近的审计记录。
      </p>
    </header>

    <div class="settings-layout">
      <!-- ============================ Main column ============================ -->
      <div class="settings-main">
        <!-- Profile -->
        <section class="card card-pad" aria-labelledby="settings-profile-title">
          <div class="card-head">
            <div>
              <h2 id="settings-profile-title" class="card-title">个人资料</h2>
              <p class="card-subtitle">这些信息会出现在工作台问候、成员列表与协作记录中</p>
            </div>
            <span class="chip chip-gold">{{ roleLabel(activeRole) }}</span>
          </div>

          <div class="profile">
            <span class="profile__avatar" aria-hidden="true">{{ profileInitials }}</span>
            <div class="profile__body">
              <form class="profile__form" novalidate @submit.prevent="saveProfile">
                <div class="field">
                  <label class="label" for="profile-name">
                    <span>显示名称</span>
                    <span class="optional">当前：{{ profileName }}</span>
                  </label>
                  <div class="profile__row">
                    <input
                      id="profile-name"
                      v-model="nameInput"
                      class="input profile__input"
                      type="text"
                      name="name"
                      maxlength="40"
                      autocomplete="name"
                      placeholder="怎么称呼你"
                      :disabled="savingProfile"
                      :aria-invalid="profileError ? 'true' : undefined"
                      aria-describedby="profile-name-hint"
                      @input="profileError = ''"
                    />
                    <button type="submit" class="btn btn-primary btn-sm profile__save" :disabled="!canSaveProfile">
                      <span v-if="savingProfile" class="spinner" aria-hidden="true" />
                      {{ savingProfile ? '保存中…' : '保存修改' }}
                    </button>
                  </div>
                  <p v-if="profileError" class="field-error" role="alert">{{ profileError }}</p>
                  <p v-else id="profile-name-hint" class="field-hint">
                    支持 1–40 个字符；修改后，工作台问候与成员列表会立即使用新的称呼。
                  </p>
                </div>
              </form>

              <div class="profile__meta">
                <span class="profile__email">
                  <Mail :size="13" :stroke-width="1.7" aria-hidden="true" />
                  {{ auth.user?.email }}
                </span>
                <span class="profile__sep" aria-hidden="true">·</span>
                <span class="profile__joined">
                  <Clock :size="13" :stroke-width="1.7" aria-hidden="true" />
                  {{ formatDate(auth.user?.created_at) }} 加入
                </span>
              </div>
            </div>
          </div>
        </section>

        <!-- Spaces -->
        <section class="card card-pad" aria-labelledby="settings-spaces-title">
          <div class="card-head">
            <div>
              <h2 id="settings-spaces-title" class="card-title">空间</h2>
              <p class="card-subtitle">个人空间与团队空间的数据、用量与成员彼此隔离</p>
            </div>
            <button type="button" class="btn btn-outline btn-sm" @click="openCreateSpace">
              <Plus :size="14" :stroke-width="2" aria-hidden="true" />
              新建团队空间
            </button>
          </div>

          <ul v-if="auth.spaces.length" class="space-list">
            <li
              v-for="space in auth.spaces"
              :key="String(space.id)"
              class="space-row"
              :class="{ 'is-active': String(space.id) === String(auth.activeSpaceId) }"
            >
              <span class="space-row__icon" :class="`space-row__icon--${space.kind}`" aria-hidden="true">
                <Users v-if="space.kind === 'team'" :size="17" :stroke-width="1.7" />
                <User v-else :size="17" :stroke-width="1.7" />
              </span>
              <div class="space-row__body">
                <p class="space-row__name">{{ space.name }}</p>
                <p class="space-row__meta">
                  {{ spaceKindLabel(space.kind) }} · {{ roleLabel(space.role) }} · {{ planLabel(space.plan) }}
                </p>
              </div>
              <span
                v-if="String(space.id) === String(auth.activeSpaceId)"
                class="chip chip-cinnabar space-row__current"
              >
                <Check :size="12" :stroke-width="2" aria-hidden="true" />
                当前空间
              </span>
              <button
                v-else
                type="button"
                class="btn btn-outline btn-sm space-row__switch"
                :disabled="switchingId !== null"
                @click="handleSwitch(space)"
              >
                <span v-if="switchingId === String(space.id)" class="spinner" aria-hidden="true" />
                {{ switchingId === String(space.id) ? '切换中…' : '切换' }}
              </button>
              <!-- The API updates the caller's *active* space on PATCH /spaces/:id,
                   so renaming is offered for the current space only (switch to rename others). -->
              <button
                v-if="String(space.id) === String(auth.activeSpaceId) && (space.role === 'owner' || space.role === 'admin')"
                type="button"
                class="btn btn-ghost btn-icon btn-sm space-row__edit"
                :aria-label="`重命名空间：${space.name}`"
                title="重命名空间"
                @click="openRename(space)"
              >
                <Pencil :size="14" :stroke-width="1.7" aria-hidden="true" />
              </button>
              <span v-else class="space-row__spacer" aria-hidden="true" />
            </li>
          </ul>
          <EmptyState
            v-else
            title="还没有可用空间"
            description="每个账号至少拥有一个个人空间。若此处为空，请刷新页面或重新登录。"
            :icon="Users"
            compact
          />

          <p class="spaces-note">
            <KeyRound :size="13" :stroke-width="1.7" aria-hidden="true" />
            每个账号最多可拥有 20 个空间；团队空间可邀请成员共同维护文档、知识库与用量。
          </p>
        </section>

        <!-- Team members -->
        <section class="card card-pad" aria-labelledby="settings-members-title">
          <div class="card-head">
            <div>
              <h2 id="settings-members-title" class="card-title">团队成员</h2>
              <p v-if="isTeamSpace" class="card-subtitle">
                「{{ activeSpace?.name }}」共 {{ membersCount }} 位成员 · 角色从高到低为所有者、管理员、成员
              </p>
              <p v-else class="card-subtitle">团队空间可以邀请成员共同维护文献与写作</p>
            </div>
            <button
              v-if="isTeamSpace && canManage"
              type="button"
              class="btn btn-primary btn-sm"
              @click="openAddMember"
            >
              <UserPlus :size="14" :stroke-width="1.9" aria-hidden="true" />
              邀请成员
            </button>
          </div>

          <template v-if="!isTeamSpace">
            <EmptyState
              title="当前是个人空间"
              description="个人空间只有你自己，适合沉淀个人文献与写作。创建团队空间后，可以邀请成员、分配管理员角色，并共享文档与知识库。"
              :icon="Users"
              compact
            >
              <button type="button" class="btn btn-outline btn-sm" @click="openCreateSpace">
                <Plus :size="14" :stroke-width="2" aria-hidden="true" />
                新建团队空间
              </button>
            </EmptyState>
          </template>

          <template v-else>
            <div v-if="membersLoading && !members.length" class="member-skeleton" aria-hidden="true">
              <div v-for="n in 3" :key="n" class="member-skeleton__row">
                <div class="skeleton" style="width: 38px; height: 38px; border-radius: 11px" />
                <div style="flex: 1">
                  <div class="skeleton skeleton-line" style="width: 28%" />
                  <div class="skeleton skeleton-line" style="width: 42%; margin-top: 7px" />
                </div>
              </div>
            </div>

            <ErrorState
              v-else-if="membersError && !members.length"
              compact
              title="成员列表没有加载出来"
              :message="membersError"
              :retrying="membersLoading"
              @retry="loadMembers"
            />

            <ul v-else-if="members.length" class="member-list">
              <li v-for="member in members" :key="String(member.user_id)" class="member-row">
                <span class="member__avatar" aria-hidden="true">{{ initialsOf(member.name, member.email) }}</span>
                <div class="member__body">
                  <p class="member__name">
                    {{ memberName(member) }}
                    <span v-if="isSelf(member)" class="member__you">你</span>
                  </p>
                  <p class="member__email">{{ member.email }}</p>
                </div>
                <div class="member__role">
                  <template v-if="canEditRole(member)">
                    <select
                      class="select select-sm member__select"
                      :value="member.role"
                      :disabled="rolePending !== null"
                      :aria-label="`调整 ${memberName(member)} 的角色`"
                      @change="onRoleChange(member, $event)"
                    >
                      <option value="member">成员</option>
                      <option value="admin">管理员</option>
                    </select>
                  </template>
                  <span
                    v-else
                    class="chip"
                    :class="member.role === 'owner' ? 'chip-gold' : member.role === 'admin' ? 'chip-sage' : 'chip-plain member__chip-plain'"
                  >
                    {{ roleLabel(member.role) }}
                  </span>
                </div>
                <span class="member__joined">{{ formatDateShort(member.created_at) }} 加入</span>
                <button
                  v-if="canRemoveMember(member)"
                  type="button"
                  class="btn btn-ghost btn-icon btn-sm member__remove"
                  :aria-label="`移除成员 ${memberName(member)}`"
                  title="移除成员"
                  @click="askRemove(member)"
                >
                  <Trash :size="14" :stroke-width="1.7" aria-hidden="true" />
                </button>
                <span v-else class="member__spacer" aria-hidden="true" />
              </li>
            </ul>

            <EmptyState
              v-else
              title="还没有其他成员"
              description="邀请同事加入这个团队空间，一起维护文献、知识库与写作。"
              :icon="UserPlus"
              compact
            >
              <button v-if="canManage" type="button" class="btn btn-outline btn-sm" @click="openAddMember">
                <UserPlus :size="14" :stroke-width="1.8" aria-hidden="true" />
                邀请成员
              </button>
            </EmptyState>

            <p v-if="!canManage" class="members-note">
              <Lock :size="13" :stroke-width="1.7" aria-hidden="true" />
              你当前是普通成员，只能查看成员列表；邀请或移除成员需要管理员或所有者权限。
            </p>
            <p v-else-if="!isOwner" class="members-note">
              <ShieldCheck :size="13" :stroke-width="1.7" aria-hidden="true" />
              管理员可以邀请或移除普通成员；任免管理员需要空间所有者操作。
            </p>
            <p v-else class="members-note">
              <ShieldCheck :size="13" :stroke-width="1.7" aria-hidden="true" />
              所有者可以邀请成员、任免管理员与移除成员；所有者的角色不可被修改或移除。
            </p>
          </template>
        </section>

        <!-- Audit log -->
        <section class="card card-pad" aria-labelledby="settings-audit-title">
          <div class="card-head">
            <div>
              <h2 id="settings-audit-title" class="card-title">审计日志</h2>
              <p class="card-subtitle">空间内最近的操作记录，仅所有者与管理员可见</p>
            </div>
            <button
              v-if="canViewAudit"
              type="button"
              class="btn btn-ghost btn-sm audit-refresh"
              :disabled="auditLoading"
              aria-label="刷新审计日志"
              @click="loadAudit"
            >
              <span v-if="auditLoading" class="spinner" aria-hidden="true" />
              <RotateCw v-else :size="14" :stroke-width="1.8" aria-hidden="true" />
              刷新
            </button>
          </div>

          <div v-if="!canViewAudit" class="audit-locked">
            <span class="audit-locked__icon" aria-hidden="true"><Lock :size="18" :stroke-width="1.7" /></span>
            <div>
              <p class="audit-locked__title">仅空间所有者与管理员可以查看审计日志</p>
              <p class="audit-locked__text">
                你当前在「{{ activeSpace?.name }}」中的角色是「{{ roleLabel(activeRole) }}」。如需查看操作记录，请联系空间所有者调整角色。
              </p>
            </div>
          </div>

          <div v-else-if="auditLoading && !auditLogs.length" class="audit-skeleton" aria-hidden="true">
            <div v-for="n in 4" :key="n" class="audit-skeleton__row">
              <div class="skeleton" style="width: 8px; height: 8px; border-radius: 50%" />
              <div style="flex: 1">
                <div class="skeleton skeleton-line" style="width: 32%" />
                <div class="skeleton skeleton-line" style="width: 52%; margin-top: 7px" />
              </div>
              <div class="skeleton skeleton-line" style="width: 48px" />
            </div>
          </div>

          <div v-else-if="auditForbidden" class="audit-locked">
            <span class="audit-locked__icon" aria-hidden="true"><Lock :size="18" :stroke-width="1.7" /></span>
            <div>
              <p class="audit-locked__title">审计日志暂不可用</p>
              <p class="audit-locked__text">
                服务端拒绝了查看请求（仅空间所有者与管理员可查看）。你当前的角色是「{{ roleLabel(activeRole) }}」，可联系空间所有者确认权限。
              </p>
            </div>
          </div>

          <ErrorState
            v-else-if="auditError && !auditLogs.length"
            compact
            title="审计日志没有加载出来"
            :message="auditError"
            :retrying="auditLoading"
            @retry="loadAudit"
          />

          <EmptyState
            v-else-if="!auditLogs.length"
            title="还没有审计记录"
            description="创建文档、邀请成员、切换空间或发起 AI 调用后，操作会记录在这里，且不包含文档正文与提示词内容。"
            :icon="ShieldCheck"
            compact
          />

          <template v-else>
            <ul class="audit-list">
              <li v-for="log in auditLogs" :key="String(log.id)" class="audit-row">
                <span class="audit-row__dot" :class="`tone-${auditActionTone(log.action)}`" aria-hidden="true" />
                <div class="audit-row__body">
                  <p class="audit-row__action">
                    {{ auditActionLabel(log.action) }}
                    <span v-if="auditResource(log)" class="audit-row__resource">{{ auditResource(log) }}</span>
                  </p>
                  <p class="audit-row__meta">
                    <span class="truncate">{{ log.user_email || '系统' }}</span>
                    <span aria-hidden="true">·</span>
                    <span :title="formatTimestamp(log.created_at)">{{ formatRelative(log.created_at) }}</span>
                    <span class="audit-row__raw mono" :title="`操作标识：${log.action}`">{{ log.action }}</span>
                  </p>
                </div>
                <time class="audit-row__time tabular" :datetime="log.created_at" :title="formatTimestamp(log.created_at)">
                  {{ formatDateShort(log.created_at) }}
                </time>
              </li>
            </ul>

            <p class="audit-foot">
              显示最近 {{ auditLogs.length }} 条，共 {{ formatNumber(auditTotal) }} 条；仅展示当前空间的操作，
              <span class="audit-foot__muted">不记录文档正文、提示词与验证码。</span>
            </p>
          </template>
        </section>
      </div>

      <!-- ============================ Side column ============================ -->
      <aside class="settings-side" aria-label="运行环境与账户信息">
        <!-- Runtime environment -->
        <section class="card card-pad" aria-labelledby="settings-runtime-title">
          <div class="card-head">
            <div>
              <h2 id="settings-runtime-title" class="card-title">运行环境</h2>
              <p class="card-subtitle">由服务端 /meta 提供的实时配置</p>
            </div>
            <span
              v-if="runtime.state.meta"
              class="chip"
              :class="runtime.state.meta.demo_mode ? 'chip-gold' : 'chip-sage'"
            >
              {{ runtime.state.meta.demo_mode ? '演示模式' : '正式环境' }}
            </span>
          </div>

          <div v-if="runtime.loading && !runtime.state.meta" class="runtime-skeleton" aria-hidden="true">
            <div v-for="n in 5" :key="n" class="runtime-skeleton__row">
              <div class="skeleton skeleton-line" style="width: 26%" />
              <div class="skeleton skeleton-line" style="width: 42%" />
            </div>
          </div>

          <ErrorState
            v-else-if="runtime.error && !runtime.state.meta"
            compact
            title="运行环境信息没有加载出来"
            :message="runtime.error"
            :retrying="runtime.loading"
            @retry="retryMeta"
          />

          <template v-else-if="runtime.state.meta">
            <div v-if="runtime.state.meta.demo_mode" class="alert alert-warn runtime-demo">
              <CircleAlert :size="15" :stroke-width="1.8" aria-hidden="true" />
              <span>
                当前为演示模式：AI 生成内容来自内置演示模型，仅用于功能演示，请勿作为真实模型输出引用。
              </span>
            </div>

            <dl class="runtime-list">
              <div class="runtime-row">
                <dt>产品</dt>
                <dd>
                  {{ runtime.state.meta.name }}
                  <span class="runtime-row__raw mono">v{{ runtime.state.meta.version }}</span>
                </dd>
              </div>
              <div class="runtime-row">
                <dt>环境</dt>
                <dd>{{ envLabel(runtime.state.meta.environment) }}</dd>
              </div>
              <div class="runtime-row">
                <dt>模型服务</dt>
                <dd>
                  {{ providerLabel(runtime.state.meta.providers?.llm, 'llm') }}
                  <span class="runtime-row__raw mono">{{ runtime.state.meta.providers?.llm || '—' }}</span>
                </dd>
              </div>
              <div class="runtime-row">
                <dt>向量服务</dt>
                <dd>
                  {{ providerLabel(runtime.state.meta.providers?.embed, 'embed') }}
                  <span class="runtime-row__raw mono">{{ runtime.state.meta.providers?.embed || '—' }}</span>
                </dd>
              </div>
              <div class="runtime-row">
                <dt>联网检索</dt>
                <dd>
                  {{ providerLabel(runtime.state.meta.providers?.search, 'search') }}
                  <span class="runtime-row__raw mono">{{ runtime.state.meta.providers?.search || '—' }}</span>
                </dd>
              </div>
            </dl>

            <div v-if="limitsList.length" class="runtime-limits">
              <p class="runtime-limits__title">当前限制</p>
              <ul class="runtime-limits__list">
                <li v-for="item in limitsList" :key="item.label" class="runtime-limits__row">
                  <span>{{ item.label }}</span>
                  <span class="tabular">{{ item.value }}</span>
                </li>
              </ul>
            </div>

            <p class="runtime-foot">
              环境与模型信息由服务端提供；如需切换模型、向量或检索服务，请联系部署管理员。
            </p>
          </template>
        </section>

        <!-- Account & session -->
        <section class="card card-pad" aria-labelledby="settings-account-title">
          <div class="card-head">
            <div>
              <h2 id="settings-account-title" class="card-title">账户与空间</h2>
              <p class="card-subtitle">当前登录账号与所在空间</p>
            </div>
          </div>

          <dl class="account-list">
            <div class="account-row">
              <dt>登录邮箱</dt>
              <dd>{{ auth.user?.email || '—' }}</dd>
            </div>
            <div class="account-row">
              <dt>当前空间</dt>
              <dd>{{ activeSpace?.name || '—' }}</dd>
            </div>
            <div class="account-row">
              <dt>空间角色</dt>
              <dd>{{ roleLabel(activeRole) }}</dd>
            </div>
            <div class="account-row">
              <dt>当前套餐</dt>
              <dd>{{ planLabel(activeSpace?.plan) }}</dd>
            </div>
          </dl>

          <div class="account-session">
            <ShieldCheck :size="15" :stroke-width="1.7" aria-hidden="true" />
            <p>
              登录状态通过 HttpOnly Cookie 维护，浏览器脚本无法读取；访问令牌失效时会自动续期一次，续期失败才会返回登录页。登录邮箱暂不支持修改。
            </p>
          </div>

          <NuxtLink to="/app/usage" class="btn btn-outline btn-sm account-usage-link">
            查看用量与计费
            <span aria-hidden="true">→</span>
          </NuxtLink>
        </section>
      </aside>
    </div>

    <!-- ============================ Modals ============================ -->
    <!-- Create team space -->
    <AppModal
      :open="createOpen"
      title="新建团队空间"
      eyebrow="Team space"
      size="sm"
      :close-on-overlay="!creating"
      :hide-close="creating"
      @update:open="createOpen = $event"
    >
      <form class="modal-form" novalidate @submit.prevent="submitCreateSpace">
        <div class="field">
          <label class="label" for="create-space-name">空间名称</label>
          <input
            id="create-space-name"
            v-model="createName"
            class="input"
            type="text"
            maxlength="40"
            placeholder="例如：数字人文课题组"
            :disabled="creating"
            :aria-invalid="createError ? 'true' : undefined"
            data-autofocus
            @input="createError = ''"
            @keydown.enter.prevent="submitCreateSpace"
          />
          <p v-if="createError" class="field-error" role="alert">{{ createError }}</p>
          <p v-else class="field-hint">
            创建后你将成为该空间的所有者，可邀请成员并设置管理员；文档、知识库与用量按空间隔离。
          </p>
        </div>
      </form>
      <template #footer>
        <button type="button" class="btn btn-ghost btn-sm" :disabled="creating" @click="createOpen = false">取消</button>
        <button type="button" class="btn btn-primary btn-sm" :disabled="creating" @click="submitCreateSpace">
          <span v-if="creating" class="spinner" aria-hidden="true" />
          {{ creating ? '正在创建…' : '创建并进入' }}
        </button>
      </template>
    </AppModal>

    <!-- Rename space -->
    <AppModal
      :open="renameOpen"
      title="重命名空间"
      eyebrow="Rename space"
      size="sm"
      :close-on-overlay="!renaming"
      :hide-close="renaming"
      @update:open="renameOpen = $event"
    >
      <form class="modal-form" novalidate @submit.prevent="submitRename">
        <div class="field">
          <label class="label" for="rename-space-name">空间名称</label>
          <input
            id="rename-space-name"
            v-model="renameName"
            class="input"
            type="text"
            maxlength="40"
            placeholder="输入新的空间名称"
            :disabled="renaming"
            :aria-invalid="renameError ? 'true' : undefined"
            data-autofocus
            @input="renameError = ''"
            @keydown.enter.prevent="submitRename"
          />
          <p v-if="renameError" class="field-error" role="alert">{{ renameError }}</p>
          <p v-else class="field-hint">
            重命名只会更改空间的显示名称，不会影响成员、文档、知识库与历史用量。
          </p>
        </div>
      </form>
      <template #footer>
        <button type="button" class="btn btn-ghost btn-sm" :disabled="renaming" @click="renameOpen = false">取消</button>
        <button type="button" class="btn btn-primary btn-sm" :disabled="renaming" @click="submitRename">
          <span v-if="renaming" class="spinner" aria-hidden="true" />
          {{ renaming ? '正在保存…' : '保存名称' }}
        </button>
      </template>
    </AppModal>

    <!-- Add member -->
    <AppModal
      :open="addOpen"
      title="邀请成员"
      eyebrow="Invite member"
      size="sm"
      :close-on-overlay="!adding"
      :hide-close="adding"
      @update:open="addOpen = $event"
    >
      <form class="modal-form" novalidate @submit.prevent="submitAddMember">
        <p class="modal-lead">
          对方需要先登录过一次 DeepWrite（这样系统才能找到账号）。添加后，对方可访问「{{ activeSpace?.name }}」中的文档与知识库。
        </p>
        <div class="field">
          <label class="label" for="add-member-email">成员邮箱</label>
          <input
            id="add-member-email"
            v-model="addEmail"
            class="input"
            type="email"
            inputmode="email"
            autocomplete="off"
            placeholder="colleague@university.edu"
            :disabled="adding"
            :aria-invalid="addError ? 'true' : undefined"
            data-autofocus
            @input="addError = ''"
          />
        </div>
        <div class="field">
          <label class="label" for="add-member-role">成员角色</label>
          <select id="add-member-role" v-model="addRole" class="select" :disabled="adding || !isOwner">
            <option v-for="option in addRoleOptions" :key="option.value" :value="option.value">
              {{ option.label }}
            </option>
          </select>
          <p class="field-hint">
            {{ isOwner ? '管理员可以邀请或移除普通成员；任免管理员仅所有者可操作。' : '管理员只能邀请普通成员；管理员角色需要由空间所有者设置。' }}
          </p>
        </div>
        <p v-if="addError" class="alert alert-error modal-alert" role="alert">
          <CircleAlert :size="15" :stroke-width="1.8" aria-hidden="true" />
          <span>{{ addError }}</span>
        </p>
      </form>
      <template #footer>
        <button type="button" class="btn btn-ghost btn-sm" :disabled="adding" @click="addOpen = false">取消</button>
        <button type="button" class="btn btn-primary btn-sm" :disabled="adding" @click="submitAddMember">
          <span v-if="adding" class="spinner" aria-hidden="true" />
          {{ adding ? '正在添加…' : '添加成员' }}
        </button>
      </template>
    </AppModal>

    <!-- Remove member confirmation -->
    <ConfirmDialog
      :open="removeOpen"
      title="移除成员"
      :description="removeDescription"
      confirm-label="移除成员"
      tone="danger"
      :loading="removing"
      @update:open="removeOpen = $event"
      @confirm="confirmRemove"
    />
  </div>
</template>

<style scoped>
.settings-page {
  padding-top: 32px;
}

/* ---------- Head ---------- */
.settings-head {
  margin-bottom: 22px;
}

.settings-head__title {
  margin-top: 11px;
  font-family: var(--font-serif);
  font-size: clamp(26px, 2.6vw, 34px);
  font-weight: 600;
  letter-spacing: 0.025em;
  line-height: 1.35;
  color: var(--ink);
}

.settings-head__period {
  color: var(--cinnabar);
}

.settings-head__sub {
  margin-top: 9px;
  max-width: 640px;
  font-size: 13px;
  line-height: 1.8;
  color: var(--ink-3);
}

/* ---------- Layout ---------- */
.settings-layout {
  display: grid;
  grid-template-columns: minmax(0, 1.55fr) minmax(0, 0.85fr);
  gap: 18px;
  align-items: start;
}

.settings-main {
  display: flex;
  flex-direction: column;
  gap: 16px;
  min-width: 0;
}

.settings-side {
  display: flex;
  flex-direction: column;
  gap: 16px;
  min-width: 0;
  position: sticky;
  top: calc(var(--topbar-h) + 18px);
}

/* ---------- Profile ---------- */
.profile {
  display: flex;
  gap: 18px;
  align-items: flex-start;
}

.profile__avatar {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 58px;
  height: 58px;
  border-radius: 16px;
  background: linear-gradient(160deg, #f1e7d2 0%, #e3d3b6 100%);
  border: 1px solid rgba(176, 138, 79, 0.35);
  color: #6a4b25;
  font-family: var(--font-serif);
  font-size: 21px;
  font-weight: 700;
  letter-spacing: 0.02em;
  box-shadow: 0 8px 18px -12px rgba(106, 75, 37, 0.45);
}

.profile__body {
  flex: 1;
  min-width: 0;
}

.profile__row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.profile__input {
  flex: 1;
  min-width: 0;
  max-width: 320px;
}

.profile__save {
  flex: none;
  height: 38px;
}

.profile__save .spinner {
  width: 13px;
  height: 13px;
  border-width: 1.5px;
}

.profile__meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 12px;
  font-size: 11.5px;
  color: var(--ink-3);
}

.profile__email,
.profile__joined {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}

.profile__email svg,
.profile__joined svg {
  color: var(--ink-4);
}

.profile__sep {
  color: var(--ink-5);
}

/* ---------- Spaces ---------- */
.space-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.space-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 11px;
  border-radius: 12px;
  border: 1px solid var(--line-soft);
  background: rgba(246, 242, 234, 0.5);
  transition: border-color 0.16s ease, background-color 0.16s ease;
  min-width: 0;
}

.space-row:hover {
  border-color: var(--line);
  background: var(--surface-sunk);
}

.space-row.is-active {
  border-color: rgba(185, 74, 47, 0.24);
  background: linear-gradient(90deg, rgba(185, 74, 47, 0.06), rgba(185, 74, 47, 0.015));
}

.space-row__icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 36px;
  height: 36px;
  border-radius: 10px;
  background: var(--surface-raised);
  border: 1px solid var(--line);
  color: var(--ink-2);
}

.space-row__icon--team {
  background: var(--gold-soft);
  color: var(--gold-deep);
  border-color: rgba(176, 138, 79, 0.22);
}

.space-row__body {
  flex: 1;
  min-width: 0;
}

.space-row__name {
  font-family: var(--font-serif);
  font-size: 14px;
  font-weight: 600;
  letter-spacing: 0.02em;
  color: var(--ink);
  line-height: 1.4;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.space-row__meta {
  margin-top: 1px;
  font-size: 10.5px;
  color: var(--ink-3);
  line-height: 1.45;
}

.space-row__current {
  flex: none;
  height: 26px;
}

.space-row__switch {
  flex: none;
  height: 30px;
}

.space-row__switch .spinner {
  width: 12px;
  height: 12px;
  border-width: 1.5px;
}

.space-row__edit {
  flex: none;
  color: var(--ink-3);
}

.space-row__edit:hover {
  color: var(--cinnabar);
  background: var(--cinnabar-wash);
}

.space-row__spacer {
  width: 30px;
  flex: none;
}

.spaces-note,
.members-note {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  margin-top: 12px;
  font-size: 11px;
  line-height: 1.65;
  color: var(--ink-4);
}

.spaces-note svg,
.members-note svg {
  flex: none;
  margin-top: 2px;
  color: var(--gold-deep);
}

/* ---------- Members ---------- */
.member-list {
  display: flex;
  flex-direction: column;
}

.member-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 2px;
  border-bottom: 1px solid var(--line-soft);
  min-width: 0;
}

.member-row:last-child {
  border-bottom: 0;
  padding-bottom: 2px;
}

.member__avatar {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 36px;
  height: 36px;
  border-radius: 10px;
  background: var(--surface-sunk);
  border: 1px solid var(--line);
  color: var(--ink-2);
  font-family: var(--font-serif);
  font-size: 12.5px;
  font-weight: 700;
}

.member__body {
  flex: 1;
  min-width: 0;
}

.member__name {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  font-weight: 550;
  color: var(--ink);
  line-height: 1.4;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.member__you {
  flex: none;
  display: inline-flex;
  align-items: center;
  height: 17px;
  padding: 0 5px;
  border-radius: 4px;
  background: var(--cinnabar-soft);
  color: var(--cinnabar-ink);
  font-size: 9px;
  font-weight: 600;
  letter-spacing: 0.04em;
}

.member__email {
  font-size: 11px;
  color: var(--ink-3);
  line-height: 1.45;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.member__role {
  flex: none;
}

.member__select {
  width: 96px;
  height: 30px;
  font-size: 11.5px;
}

.member__chip-plain {
  background: transparent;
  border-color: var(--line);
  color: var(--ink-3);
}

.member__joined {
  flex: none;
  width: 74px;
  text-align: right;
  font-size: 10.5px;
  color: var(--ink-4);
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.member__remove {
  flex: none;
  color: var(--ink-4);
  width: 30px;
  height: 30px;
}

.member__remove:hover {
  color: var(--danger);
  background: var(--danger-soft);
}

.member__spacer {
  width: 30px;
  flex: none;
}

.member-skeleton {
  padding: 4px 0;
}

.member-skeleton__row {
  display: flex;
  align-items: center;
  gap: 11px;
  padding: 12px 0;
}

/* ---------- Audit ---------- */
.audit-refresh {
  color: var(--ink-3);
  font-size: 12px;
}

.audit-refresh .spinner {
  width: 13px;
  height: 13px;
  border-width: 1.5px;
}

.audit-list {
  display: flex;
  flex-direction: column;
}

.audit-row {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 10px 0;
  border-bottom: 1px solid var(--line-soft);
  min-width: 0;
}

.audit-row:last-child {
  border-bottom: 0;
}

.audit-row__dot {
  flex: none;
  width: 7px;
  height: 7px;
  margin-top: 6px;
  border-radius: 50%;
  background: var(--ink-4);
}

.audit-row__dot.tone-cinnabar {
  background: var(--cinnabar);
}

.audit-row__dot.tone-gold {
  background: var(--gold);
}

.audit-row__dot.tone-sage {
  background: var(--sage);
}

.audit-row__dot.tone-ink {
  background: var(--ink-4);
}

.audit-row__body {
  flex: 1;
  min-width: 0;
}

.audit-row__action {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 12.5px;
  font-weight: 550;
  color: var(--ink);
  line-height: 1.5;
}

.audit-row__resource {
  display: inline-flex;
  align-items: center;
  height: 19px;
  padding: 0 6px;
  border-radius: 5px;
  background: var(--surface-sunk);
  border: 1px solid var(--line-soft);
  font-size: 9.5px;
  font-weight: 400;
  letter-spacing: 0.02em;
  color: var(--ink-3);
  font-family: var(--font-mono);
}

.audit-row__meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
  margin-top: 2px;
  font-size: 10.5px;
  color: var(--ink-3);
  line-height: 1.5;
  min-width: 0;
}

.audit-row__raw {
  margin-left: 2px;
  font-size: 9px;
  color: var(--ink-5);
  letter-spacing: 0;
}

.audit-row__time {
  flex: none;
  font-size: 10px;
  color: var(--ink-4);
  padding-top: 3px;
  white-space: nowrap;
}

.audit-foot {
  margin-top: 12px;
  padding-top: 11px;
  border-top: 1px solid var(--line-soft);
  font-size: 10.5px;
  line-height: 1.65;
  color: var(--ink-3);
}

.audit-foot__muted {
  color: var(--ink-4);
}

.audit-locked {
  display: flex;
  align-items: flex-start;
  gap: 11px;
  padding: 16px;
  border-radius: 12px;
  background: var(--surface-sunk);
  border: 1px dashed var(--line-strong);
}

.audit-locked__icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 38px;
  height: 38px;
  border-radius: 11px;
  background: var(--surface-raised);
  border: 1px solid var(--line);
  color: var(--gold-deep);
}

.audit-locked__title {
  font-family: var(--font-serif);
  font-size: 14px;
  font-weight: 600;
  color: var(--ink);
  line-height: 1.45;
}

.audit-locked__text {
  margin-top: 3px;
  font-size: 11.5px;
  line-height: 1.7;
  color: var(--ink-3);
}

.audit-skeleton__row {
  display: flex;
  align-items: flex-start;
  gap: 11px;
  padding: 12px 0;
}

/* ---------- Runtime side ---------- */
.runtime-demo {
  margin-bottom: 13px;
  padding: 9px 10px;
  font-size: 11.5px;
  line-height: 1.6;
}

.runtime-list,
.account-list {
  display: flex;
  flex-direction: column;
  margin: 0;
}

.runtime-row,
.account-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 14px;
  padding: 9px 0;
  border-bottom: 1px solid var(--line-soft);
  min-width: 0;
}

.runtime-row:last-child,
.account-row:last-child {
  border-bottom: 0;
}

.runtime-row dt,
.account-row dt {
  flex: none;
  font-size: 11px;
  color: var(--ink-4);
  letter-spacing: 0.03em;
}

.runtime-row dd,
.account-row dd {
  margin: 0;
  font-size: 12px;
  color: var(--ink);
  line-height: 1.5;
  text-align: right;
  min-width: 0;
  word-break: break-word;
}

.runtime-row__raw {
  display: inline-block;
  margin-left: 5px;
  padding: 1px 4px;
  border-radius: 4px;
  background: var(--surface-sunk);
  font-size: 9.5px;
  color: var(--ink-3);
  vertical-align: 1px;
}

.runtime-limits {
  margin-top: 13px;
  padding-top: 12px;
  border-top: 1px solid var(--line-soft);
}

.runtime-limits__title {
  font-size: 10px;
  font-weight: 600;
  letter-spacing: 0.12em;
  color: var(--ink-3);
  text-transform: uppercase;
  margin-bottom: 6px;
}

.runtime-limits__row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  padding: 3px 0;
  font-size: 11px;
  color: var(--ink-3);
}

.runtime-limits__row span:last-child {
  color: var(--ink-2);
  font-weight: 500;
  text-align: right;
}

.runtime-foot {
  margin-top: 13px;
  padding-top: 11px;
  border-top: 1px solid var(--line-soft);
  font-size: 10.5px;
  line-height: 1.65;
  color: var(--ink-4);
}

.runtime-skeleton__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 11px 0;
  border-bottom: 1px solid var(--line-soft);
}

.account-session {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin-top: 12px;
  padding: 10px 11px;
  border-radius: 10px;
  background: var(--sage-soft);
  border: 1px solid rgba(100, 118, 106, 0.16);
  font-size: 11px;
  line-height: 1.7;
  color: #445446;
}

.account-session svg {
  flex: none;
  margin-top: 2px;
  color: #4d5f52;
}

.account-usage-link {
  margin-top: 13px;
  width: 100%;
  justify-content: space-between;
}

/* ---------- Modal forms ---------- */
.modal-form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.modal-lead {
  font-size: 12.5px;
  line-height: 1.7;
  color: var(--ink-2);
}

.modal-alert {
  padding: 9px 11px;
  font-size: 12px;
  word-break: break-word;
}

/* ---------- Responsive ---------- */
@media (max-width: 1024px) {
  .settings-layout {
    grid-template-columns: minmax(0, 1fr);
  }

  .settings-side {
    position: static;
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    align-items: start;
  }
}

@media (max-width: 768px) {
  .settings-page {
    padding-top: 20px;
  }

  .settings-head {
    margin-bottom: 16px;
  }

  .settings-head__title {
    font-size: 25px;
  }

  .settings-side {
    grid-template-columns: minmax(0, 1fr);
  }

  .profile {
    gap: 12px;
  }

  .profile__avatar {
    width: 48px;
    height: 48px;
    border-radius: 13px;
    font-size: 17px;
  }

  .profile__row {
    flex-wrap: wrap;
  }

  .profile__input {
    max-width: none;
    flex: 1 1 100%;
  }

  .profile__save {
    width: 100%;
  }

  .space-row {
    flex-wrap: wrap;
  }

  .space-row__current {
    order: 5;
  }

  .space-row__joined,
  .member__joined {
    display: none;
  }

  .member-row {
    flex-wrap: wrap;
    gap: 8px;
  }

  .member__body {
    flex: 1 1 calc(100% - 90px);
  }

  .member__role {
    margin-left: 46px;
  }

  .member__remove,
  .member__spacer {
    margin-left: auto;
  }

  .audit-row__raw {
    display: none;
  }
}
</style>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowLeft,
  ArrowRight,
  Check,
  CircleAlert,
  Copy,
  Info,
  Mail,
  RotateCw,
  ShieldCheck,
} from 'lucide-vue-next'
import type { OtpRequestResult } from '~/types/api'
import { toApiError } from '~/utils/http'
import { safeRedirectPath } from '~/utils/format'

definePageMeta({ layout: 'auth' })
useHead({ title: '登录' }) // renders as “登录 · DeepWrite” (titleTemplate in nuxt.config)

const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]{2,}$/
const RESEND_SECONDS = 60

const auth = useAuth()
const api = useApi()
const runtime = useRuntimeMeta()
const route = useRoute()
const router = useRouter()
const toast = useToast()

const step = ref<'email' | 'code'>('email')
const email = ref('')
const name = ref('')
const code = ref('')
const sending = ref(false)
const verifying = ref(false)
const resending = ref(false)
const error = ref('')
const info = ref('')
const devCode = ref('')
const cooldown = ref(0)
const copied = ref(false)

const emailInput = ref<HTMLInputElement | null>(null)
const otpRef = ref<{ focus: () => void; selectAll: () => void } | null>(null)
let cooldownTimer: ReturnType<typeof setInterval> | null = null
let copiedTimer: ReturnType<typeof setTimeout> | null = null

const normalizedEmail = computed(() => email.value.trim().toLowerCase())
const isEmailValid = computed(() => EMAIL_RE.test(normalizedEmail.value))
const isBusy = computed(() => sending.value || verifying.value)
const canSubmit = computed(() => {
  if (step.value === 'email') return isEmailValid.value && !sending.value
  return /^\d{6}$/.test(code.value) && !verifying.value
})

function clearError(): void {
  if (error.value) error.value = ''
}

function startCooldown(seconds = RESEND_SECONDS): void {
  if (cooldownTimer) clearInterval(cooldownTimer)
  cooldown.value = seconds
  cooldownTimer = setInterval(() => {
    cooldown.value -= 1
    if (cooldown.value <= 0) {
      cooldown.value = 0
      if (cooldownTimer) {
        clearInterval(cooldownTimer)
        cooldownTimer = null
      }
    }
  }, 1000)
}

function stopCooldown(): void {
  if (cooldownTimer) {
    clearInterval(cooldownTimer)
    cooldownTimer = null
  }
  cooldown.value = 0
}

async function requestCode(isResend = false): Promise<void> {
  if (isBusy.value) return
  clearError()
  if (!isEmailValid.value) {
    error.value = '请输入有效的邮箱地址，例如 name@university.edu'
    emailInput.value?.focus()
    return
  }
  if (isResend && cooldown.value > 0) return

  if (isResend) resending.value = true
  else sending.value = true
  try {
    const result = await api.post<OtpRequestResult>(
      '/auth/otp/request',
      { email: normalizedEmail.value },
      { silent: true, skipRefresh: true, redirectOnAuthFailure: false },
    )
    devCode.value = result?.dev_code || ''
    info.value = result?.message || '验证码已发送，请查收邮箱'
    if (!isResend) {
      step.value = 'code'
      code.value = ''
    } else {
      code.value = ''
      error.value = ''
    }
    startCooldown()
    await nextTick()
    otpRef.value?.focus()
  } catch (err) {
    const apiError = toApiError(err)
    error.value = apiError.message
  } finally {
    if (isResend) resending.value = false
    else sending.value = false
  }
}

async function verifyCode(): Promise<void> {
  if (verifying.value) return
  clearError()
  if (!/^\d{6}$/.test(code.value)) {
    error.value = '请输入 6 位数字验证码'
    otpRef.value?.focus()
    return
  }
  verifying.value = true
  try {
    await auth.login(normalizedEmail.value, code.value, name.value)
    toast.success('登录成功', `欢迎回来，${auth.user?.name || '研究者'}`)
    const target = safeRedirectPath(route.query.redirect, '/app')
    await router.replace(target)
  } catch (err) {
    const apiError = toApiError(err)
    error.value = apiError.message
    // A wrong/expired code clears the boxes so the user can retype without
    // manually deleting six digits; network failures keep the entered code.
    if (['invalid_otp', 'otp_expired', 'otp_too_many_attempts'].includes(apiError.code)) {
      code.value = ''
      await nextTick()
      otpRef.value?.focus()
    }
  } finally {
    verifying.value = false
  }
}

async function handleSubmit(): Promise<void> {
  if (step.value === 'email') await requestCode(false)
  else await verifyCode()
}

function backToEmail(): void {
  if (isBusy.value) return
  step.value = 'email'
  code.value = ''
  devCode.value = ''
  info.value = ''
  error.value = ''
  stopCooldown()
  void nextTick(() => emailInput.value?.focus())
}

function fillDevCode(): void {
  if (!devCode.value) return
  code.value = devCode.value
  clearError()
  void nextTick(() => otpRef.value?.focus())
}

async function copyDevCode(): Promise<void> {
  if (!devCode.value) return
  try {
    await navigator.clipboard.writeText(devCode.value)
    copied.value = true
    toast.success('已复制验证码')
    if (copiedTimer) clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => {
      copied.value = false
    }, 2000)
  } catch {
    toast.warning('浏览器未允许访问剪贴板', '请手动选中上方的验证码复制。')
  }
}

function retryMeta(): void {
  void runtime.loadMeta(true)
}

onMounted(() => {
  void runtime.loadMeta()
  void nextTick(() => emailInput.value?.focus())
})

onBeforeUnmount(() => {
  if (cooldownTimer) clearInterval(cooldownTimer)
  if (copiedTimer) clearTimeout(copiedTimer)
})
</script>

<template>
  <div class="login">
    <AuthEditorial class="login__editorial" />

    <section class="login__panel grain" aria-label="登录表单">
      <div class="login__panel-inner">
        <div class="login__mobile-brand">
          <BrandMark :size="34" tone="ink" :tagline="true" wordmark-size="md" />
        </div>

        <header class="login__head">
          <p class="eyebrow">{{ step === 'email' ? '登录 · Sign in' : '验证 · Verify' }}</p>
          <h1 class="login__title">{{ step === 'email' ? '回到你的书桌前' : '查收验证码' }}</h1>
          <p class="login__sub">
            {{
              step === 'email'
                ? '输入邮箱，我们会发送一个 6 位验证码。无需密码，首次登录会自动创建账号与个人空间。'
                : '请输入邮件中的 6 位数字验证码，验证通过后即可进入工作台。'
            }}
          </p>
        </header>

        <div v-if="runtime.demoMode" class="alert alert-info login__demo">
          <Info :size="16" :stroke-width="1.8" aria-hidden="true" />
          <span>
            <strong>演示模式已开启。</strong>当前使用内置演示模型与本地数据，验证码会直接显示在页面上，不会发送真实邮件。
          </span>
        </div>
        <div v-else-if="runtime.error" class="alert alert-warn login__meta-error">
          <CircleAlert :size="16" :stroke-width="1.8" aria-hidden="true" />
          <span class="login__meta-text">
            暂时无法获取服务信息，请确认后端服务已启动。
            <button type="button" class="btn-link" :disabled="runtime.loading" @click="retryMeta">
              {{ runtime.loading ? '正在重试…' : '重新检测' }}
            </button>
          </span>
        </div>

        <div v-if="error" class="alert alert-error login__error" role="alert">
          <CircleAlert :size="16" :stroke-width="1.8" aria-hidden="true" />
          <span>{{ error }}</span>
        </div>

        <form class="login__form" novalidate @submit.prevent="handleSubmit">
          <Transition name="step" mode="out-in">
            <!-- Step 1: email (+ optional display name for first sign-in) -->
            <div v-if="step === 'email'" key="email" class="login__step">
              <div class="field">
                <label class="label" for="login-email">
                  <span>邮箱</span>
                  <span class="optional">用于接收验证码</span>
                </label>
                <div class="login__input-wrap">
                  <Mail class="login__input-icon" :size="16" :stroke-width="1.7" aria-hidden="true" />
                  <input
                    id="login-email"
                    ref="emailInput"
                    v-model="email"
                    class="input login__input"
                    type="email"
                    name="email"
                    inputmode="email"
                    autocomplete="email"
                    autocapitalize="off"
                    spellcheck="false"
                    placeholder="name@university.edu"
                    :disabled="sending"
                    :aria-invalid="error ? 'true' : undefined"
                    @input="clearError"
                  />
                </div>
              </div>

              <div class="field">
                <label class="label" for="login-name">
                  <span>怎么称呼您</span>
                  <span class="optional">选填 · 首次登录时使用</span>
                </label>
                <input
                  id="login-name"
                  v-model="name"
                  class="input login__input login__input--plain"
                  type="text"
                  name="name"
                  autocomplete="name"
                  maxlength="40"
                  placeholder="例如：林知远 老师"
                  :disabled="sending"
                />
                <p class="field-hint">将用于工作台问候与团队协作，之后可在设置中修改。</p>
              </div>

              <button type="submit" class="btn btn-primary btn-lg btn-block login__submit" :disabled="!canSubmit">
                <span v-if="sending" class="spinner" aria-hidden="true" />
                <span>{{ sending ? '正在发送验证码…' : '发送验证码' }}</span>
                <ArrowRight v-if="!sending" :size="16" :stroke-width="1.9" aria-hidden="true" />
              </button>
              <p class="login__micro">无需密码 · 首次登录自动创建账号与个人空间</p>
            </div>

            <!-- Step 2: OTP -->
            <div v-else key="code" class="login__step">
              <div class="login__sent">
                <span class="login__sent-icon" aria-hidden="true">
                  <Mail :size="17" :stroke-width="1.7" />
                </span>
                <div class="login__sent-text">
                  <p class="login__sent-title">{{ info || '验证码已发送，请查收邮箱' }}</p>
                  <p class="login__sent-sub">
                    已发送至 <strong>{{ normalizedEmail }}</strong>
                  </p>
                </div>
                <button type="button" class="btn-link login__change" :disabled="isBusy" @click="backToEmail">
                  修改
                </button>
              </div>

              <div v-if="devCode" class="devcode">
                <div class="devcode__head">
                  <span class="devcode__tag">DEV</span>
                  <span class="devcode__label">开发模式验证码</span>
                  <span class="devcode__note">不会发送真实邮件</span>
                </div>
                <div class="devcode__row">
                  <span class="devcode__num" aria-label="开发模式验证码">{{ devCode }}</span>
                  <div class="devcode__actions">
                    <button
                      type="button"
                      class="btn btn-outline btn-sm"
                      :aria-label="copied ? '验证码已复制' : '复制验证码'"
                      @click="copyDevCode"
                    >
                      <Check v-if="copied" :size="14" :stroke-width="2" aria-hidden="true" />
                      <Copy v-else :size="14" :stroke-width="1.8" aria-hidden="true" />
                      {{ copied ? '已复制' : '复制' }}
                    </button>
                    <button type="button" class="btn btn-soft btn-sm" @click="fillDevCode">填入验证码</button>
                  </div>
                </div>
              </div>

              <div class="field">
                <div class="login__otp-head">
                  <span class="label">6 位验证码</span>
                  <span class="login__otp-hint">10 分钟内有效 · 最多尝试 5 次</span>
                </div>
                <OtpInput
                  ref="otpRef"
                  v-model="code"
                  :disabled="verifying"
                  :invalid="Boolean(error)"
                  autofocus
                  @update:model-value="clearError"
                />
              </div>

              <button type="submit" class="btn btn-primary btn-lg btn-block login__submit" :disabled="!canSubmit">
                <span v-if="verifying" class="spinner" aria-hidden="true" />
                <span>{{ verifying ? '正在验证并进入…' : '验证并进入工作台' }}</span>
                <ArrowRight v-if="!verifying" :size="16" :stroke-width="1.9" aria-hidden="true" />
              </button>

              <div class="login__resend">
                <template v-if="cooldown > 0">
                  <span>没有收到邮件？</span>
                  <span class="login__resend-muted">{{ cooldown }} 秒后可重新发送</span>
                </template>
                <template v-else>
                  <span>没有收到邮件？</span>
                  <button type="button" class="btn-link" :disabled="resending" @click="requestCode(true)">
                    {{ resending ? '正在重新发送…' : '重新发送验证码' }}
                  </button>
                </template>
              </div>

              <button type="button" class="btn btn-ghost btn-sm login__back" :disabled="isBusy" @click="backToEmail">
                <ArrowLeft :size="14" :stroke-width="1.9" aria-hidden="true" />
                更换邮箱
              </button>
            </div>
          </Transition>
        </form>

        <div class="login__trust">
          <ShieldCheck :size="14" :stroke-width="1.7" aria-hidden="true" />
          <span>科研诚信提示：AI 生成内容仅供参考，请核实引用与事实。</span>
        </div>

        <p class="login__foot">
          DeepWrite · 研究与写作，在同一张纸上发生
        </p>
      </div>

      <p class="login__folio" aria-hidden="true">DEEPWRITE · 研究与写作工作台</p>
    </section>
  </div>
</template>

<style scoped>
.login {
  display: grid;
  grid-template-columns: minmax(0, 1.04fr) minmax(0, 0.96fr);
  min-height: 100vh;
  background: var(--paper);
}

.login__editorial {
  position: sticky;
  top: 0;
  height: 100vh;
  min-height: 640px;
}

.login__panel {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 52px 44px 40px;
  background:
    radial-gradient(70% 50% at 100% 0%, rgba(176, 138, 79, 0.1) 0%, rgba(176, 138, 79, 0) 62%),
    radial-gradient(60% 44% at 0% 100%, rgba(185, 74, 47, 0.05) 0%, rgba(185, 74, 47, 0) 60%),
    var(--paper);
}

.login__panel-inner {
  width: 100%;
  max-width: 408px;
  position: relative;
  z-index: 1;
  animation: dw-fade-up 0.5s cubic-bezier(0.22, 1, 0.36, 1) both;
}

.login__mobile-brand {
  display: none;
  margin-bottom: 30px;
}

.login__head {
  margin-bottom: 24px;
}

.login__title {
  margin-top: 12px;
  font-family: var(--font-serif);
  font-size: 31px;
  font-weight: 600;
  letter-spacing: 0.03em;
  line-height: 1.32;
  color: var(--ink);
}

.login__sub {
  margin-top: 11px;
  font-size: 13px;
  line-height: 1.8;
  color: var(--ink-3);
  max-width: 380px;
}

.login__demo,
.login__meta-error,
.login__error {
  margin-bottom: 18px;
  align-items: flex-start;
}

.login__demo strong {
  font-weight: 600;
  color: var(--ink);
}

.login__meta-text {
  flex: 1;
}

.login__form {
  min-height: 0;
}

.login__step {
  display: flex;
  flex-direction: column;
  gap: 18px;
  min-height: 0;
}

.login__input-wrap {
  position: relative;
}

.login__input-icon {
  position: absolute;
  left: 13px;
  top: 50%;
  transform: translateY(-50%);
  color: var(--ink-4);
  pointer-events: none;
  z-index: 1;
}

.login__input {
  height: 46px;
  font-size: 14.5px;
  padding-left: 38px;
  border-radius: 11px;
  background: var(--surface-raised);
}

.login__input--plain {
  padding-left: 13px;
}

.login__input:focus {
  border-color: var(--cinnabar);
}

.login__submit {
  width: 100%;
  margin-top: 2px;
  height: 48px;
  font-size: 14.5px;
  border-radius: 12px;
}

.login__submit:disabled {
  background: #c9806d;
  border-color: #c9806d;
  opacity: 0.85;
  box-shadow: none;
}

.login__micro {
  text-align: center;
  font-size: 11.5px;
  color: var(--ink-4);
  letter-spacing: 0.03em;
  margin-top: -4px;
}

.login__sent {
  display: flex;
  align-items: center;
  gap: 11px;
  padding: 11px 12px;
  border: 1px solid var(--line);
  border-radius: 12px;
  background: var(--surface);
}

.login__sent-icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  border-radius: 10px;
  background: var(--gold-soft);
  color: var(--gold-deep);
  border: 1px solid rgba(176, 138, 79, 0.22);
}

.login__sent-text {
  flex: 1;
  min-width: 0;
}

.login__sent-title {
  font-size: 12.5px;
  font-weight: 550;
  color: var(--ink);
  line-height: 1.45;
}

.login__sent-sub {
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--ink-3);
  line-height: 1.45;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.login__sent-sub strong {
  font-weight: 500;
  color: var(--ink-2);
}

.login__change {
  flex: none;
  align-self: flex-start;
  margin-top: 2px;
  font-size: 12px;
}

.devcode {
  position: relative;
  padding: 11px 13px 12px;
  border-radius: 12px;
  background: linear-gradient(180deg, #fbf8f0 0%, #f6f0e3 100%);
  border: 1px dashed rgba(176, 138, 79, 0.5);
}

.devcode__head {
  display: flex;
  align-items: center;
  gap: 7px;
  margin-bottom: 7px;
  line-height: 1.3;
}

.devcode__tag {
  display: inline-flex;
  align-items: center;
  height: 17px;
  padding: 0 5px;
  border-radius: 4px;
  background: var(--forest);
  color: var(--gold-soft);
  font-family: var(--font-mono);
  font-size: 8.5px;
  font-weight: 600;
  letter-spacing: 0.1em;
}

.devcode__label {
  font-size: 11.5px;
  font-weight: 550;
  color: var(--ink-2);
  letter-spacing: 0.02em;
}

.devcode__note {
  margin-left: auto;
  font-size: 10.5px;
  color: var(--ink-4);
  white-space: nowrap;
}

.devcode__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.devcode__num {
  font-family: var(--font-serif);
  font-size: 26px;
  font-weight: 700;
  letter-spacing: 0.16em;
  color: var(--cinnabar-ink);
  line-height: 1.1;
  font-variant-numeric: tabular-nums;
}

.devcode__actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

.login__otp-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}

.login__otp-hint {
  font-size: 11px;
  color: var(--ink-4);
}

.login__resend {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: wrap;
  gap: 4px;
  font-size: 12px;
  color: var(--ink-3);
  line-height: 1.5;
  margin-top: -4px;
}

.login__resend-muted {
  color: var(--ink-4);
  font-variant-numeric: tabular-nums;
}

.login__back {
  align-self: center;
  color: var(--ink-3);
  font-size: 12px;
  height: 30px;
  margin-top: -8px;
}

.login__trust {
  display: flex;
  align-items: flex-start;
  justify-content: center;
  gap: 7px;
  margin-top: 30px;
  padding-top: 18px;
  border-top: 1px solid var(--line);
  font-size: 11px;
  line-height: 1.6;
  color: var(--ink-4);
  text-align: center;
}

.login__trust svg {
  flex: none;
  margin-top: 2px;
  color: var(--gold-deep);
}

.login__foot {
  margin-top: 10px;
  text-align: center;
  font-size: 10px;
  letter-spacing: 0.1em;
  color: var(--ink-5);
}

.login__folio {
  position: absolute;
  right: 26px;
  top: 30px;
  font-size: 9px;
  font-weight: 500;
  letter-spacing: 0.24em;
  color: var(--ink-4);
  writing-mode: vertical-rl;
  opacity: 0.8;
}

.step-enter-active,
.step-leave-active {
  transition: opacity 0.2s ease, transform 0.22s cubic-bezier(0.22, 1, 0.36, 1);
}

.step-enter-from {
  opacity: 0;
  transform: translateY(8px);
}

.step-leave-to {
  opacity: 0;
  transform: translateY(-6px);
}

@media (max-width: 980px) {
  .login {
    grid-template-columns: minmax(0, 1fr);
  }

  .login__editorial {
    display: none;
  }

  .login__panel {
    min-height: 100vh;
    align-items: flex-start;
    padding: 40px 22px 40px;
  }

  .login__panel-inner {
    max-width: 440px;
    margin: 0 auto;
    padding-top: 4vh;
  }

  .login__mobile-brand {
    display: block;
  }

  .login__folio {
    display: none;
  }
}

@media (max-width: 420px) {
  .login__panel {
    padding: 26px 16px 32px;
  }

  .login__panel-inner {
    padding-top: 2vh;
  }

  .login__title {
    font-size: 27px;
  }

  .login__mobile-brand {
    margin-bottom: 24px;
  }
}
</style>

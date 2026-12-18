<script setup lang="ts">
// Boot splash shown while the session is being resolved, so users never see a
// flash of the login page before their authenticated shell.
</script>

<template>
  <div class="splash grain" role="status" aria-live="polite" aria-label="正在载入 DeepWrite">
    <div class="splash__inner">
      <BrandMark :size="52" tone="ink" :tagline="true" wordmark-size="lg" />
      <div class="splash__track" aria-hidden="true"><span class="splash__ink" /></div>
      <p class="splash__text">正在展平纸页，载入你的工作台…</p>
    </div>
    <p class="splash__foot">DeepWrite · 研究与写作，在同一张纸上发生</p>
  </div>
</template>

<style scoped>
.splash {
  position: fixed;
  inset: 0;
  z-index: 100;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 28px;
  background:
    radial-gradient(70% 55% at 50% 38%, #faf6ee 0%, rgba(250, 246, 238, 0) 70%),
    var(--paper);
}

.splash__inner {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 26px;
  animation: dw-fade-up 0.5s ease both;
}

.splash__track {
  width: 168px;
  height: 1px;
  background: rgba(34, 32, 27, 0.12);
  overflow: hidden;
  border-radius: 999px;
}

.splash__ink {
  display: block;
  width: 42%;
  height: 100%;
  background: linear-gradient(90deg, transparent, var(--cinnabar), transparent);
  animation: splash-sweep 1.15s cubic-bezier(0.45, 0, 0.25, 1) infinite;
}

.splash__text {
  font-family: var(--font-serif);
  font-size: 13px;
  letter-spacing: 0.12em;
  color: var(--ink-3);
}

.splash__foot {
  position: absolute;
  bottom: 32px;
  font-size: 11px;
  letter-spacing: 0.18em;
  color: var(--ink-4);
}

@keyframes splash-sweep {
  0% {
    transform: translateX(-110%);
  }
  100% {
    transform: translateX(360%);
  }
}
</style>

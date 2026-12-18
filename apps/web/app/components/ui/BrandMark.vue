<script setup lang="ts">
withDefaults(
  defineProps<{
    /** Height of the seal mark in px. */
    size?: number
    /** Text tone: `ink` for paper surfaces, `light` for dark forest panels. */
    tone?: 'ink' | 'light'
    /** Show the wordmark next to the seal. */
    wordmark?: boolean
    /** Show the tagline under the wordmark. */
    tagline?: boolean
    /** Wordmark-only lockup for tight spaces. */
    wordmarkSize?: 'sm' | 'md' | 'lg'
  }>(),
  { size: 34, tone: 'ink', wordmark: true, tagline: false, wordmarkSize: 'md' },
)
</script>

<template>
  <span class="brand" :class="[`brand--${tone}`]" :style="{ '--mark-size': `${size}px` }">
    <svg
      class="brand__seal"
      :width="size"
      :height="size"
      viewBox="0 0 64 64"
      role="img"
      aria-label="DeepWrite 印章标识"
    >
      <rect width="64" height="64" rx="14" fill="#b94a2f" />
      <rect x="1" y="1" width="62" height="62" rx="13" fill="none" stroke="#f8f1e5" stroke-opacity="0.22" stroke-width="1.4" />
      <path
        d="M13 15.5h18.8c11.2 0 19.2 7 19.2 16.5S43 48.5 31.8 48.5H13V15.5Z"
        fill="#fbf6ec"
      />
      <path
        d="M22.5 24h9.4c5.3 0 9 3.2 9 8s-3.7 8-9 8h-9.4V24Z"
        fill="#b94a2f"
      />
      <path d="M22.5 24h4.4v16h-4.4V24Z" fill="#fbf6ec" />
      <circle cx="49.5" cy="49.5" r="5" fill="#f4e7c9" />
    </svg>
    <span v-if="wordmark" class="brand__text">
      <span class="brand__wordmark" :class="`brand__wordmark--${wordmarkSize}`">DeepWrite</span>
      <span v-if="tagline" class="brand__tagline">研究与写作，在同一张纸上发生</span>
    </span>
  </span>
</template>

<style scoped>
.brand {
  display: inline-flex;
  align-items: center;
  gap: 11px;
  min-width: 0;
  color: var(--ink);
  line-height: 1;
}

.brand--light {
  color: var(--on-forest);
}

.brand__seal {
  flex: none;
  filter: drop-shadow(0 3px 6px rgba(60, 20, 10, 0.18));
}

.brand__text {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.brand__wordmark {
  font-family: var(--font-serif);
  font-weight: 700;
  letter-spacing: 0.015em;
  white-space: nowrap;
  color: inherit;
}

.brand__wordmark--sm {
  font-size: 16px;
}

.brand__wordmark--md {
  font-size: 19px;
}

.brand__wordmark--lg {
  font-size: 24px;
}

.brand__tagline {
  font-family: var(--font-sans);
  font-size: 10.5px;
  letter-spacing: 0.14em;
  color: var(--ink-3);
  white-space: nowrap;
}

.brand--light .brand__tagline {
  color: var(--on-forest-faint);
}
</style>

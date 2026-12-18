<script setup lang="ts">
import { computed } from 'vue'
import { parseRichText } from '~/utils/research'

const props = withDefaults(
  defineProps<{
    text: string
    /** Show the blinking caret after the last block while tokens are still arriving. */
    streaming?: boolean
  }>(),
  { streaming: false },
)

const blocks = computed(() => parseRichText(props.text))
const lastIndex = computed(() => blocks.value.length - 1)
const tailCaret = computed(() => {
  if (!props.streaming || blocks.value.length === 0) return false
  const last = blocks.value[blocks.value.length - 1]
  return last ? last.type === 'code' || last.type === 'divider' : false
})
</script>

<template>
  <div class="answer msg-text">
    <template v-for="(block, index) in blocks" :key="index">
      <!-- Paragraph (line breaks preserved) -->
      <p v-if="block.type === 'paragraph'" class="answer__p">
        <template v-for="(segment, segIndex) in block.segments || []" :key="segIndex">
          <strong v-if="segment.bold" class="answer__strong">{{ segment.text }}</strong>
          <code v-else-if="segment.code" class="answer__code">{{ segment.text }}</code>
          <template v-else>{{ segment.text }}</template>
        </template>
        <span v-if="streaming && index === lastIndex" class="stream-caret" aria-hidden="true" />
      </p>

      <!-- Heading -->
      <h3 v-else-if="block.type === 'heading'" class="answer__heading" :class="`answer__heading--${block.level || 3}`">
        <template v-for="(segment, segIndex) in block.segments || []" :key="segIndex">
          <strong v-if="segment.bold" class="answer__strong">{{ segment.text }}</strong>
          <code v-else-if="segment.code" class="answer__code">{{ segment.text }}</code>
          <template v-else>{{ segment.text }}</template>
        </template>
        <span v-if="streaming && index === lastIndex" class="stream-caret" aria-hidden="true" />
      </h3>

      <!-- List item (ordered numbers and bullets kept) -->
      <div
        v-else-if="block.type === 'list'"
        class="answer__li"
        :style="{ paddingLeft: `${Math.min(3, block.indent || 0) * 16}px` }"
      >
        <span class="answer__marker" :class="{ 'answer__marker--bullet': !block.ordered }" aria-hidden="true">
          {{ block.marker || '•' }}
        </span>
        <p class="answer__li-text">
          <template v-for="(segment, segIndex) in block.segments || []" :key="segIndex">
            <strong v-if="segment.bold" class="answer__strong">{{ segment.text }}</strong>
            <code v-else-if="segment.code" class="answer__code">{{ segment.text }}</code>
            <template v-else>{{ segment.text }}</template>
          </template>
          <span v-if="streaming && index === lastIndex" class="stream-caret" aria-hidden="true" />
        </p>
      </div>

      <!-- Blockquote -->
      <blockquote v-else-if="block.type === 'quote'" class="answer__quote">
        <template v-for="(segment, segIndex) in block.segments || []" :key="segIndex">
          <strong v-if="segment.bold" class="answer__strong">{{ segment.text }}</strong>
          <code v-else-if="segment.code" class="answer__code">{{ segment.text }}</code>
          <template v-else>{{ segment.text }}</template>
        </template>
        <span v-if="streaming && index === lastIndex" class="stream-caret" aria-hidden="true" />
      </blockquote>

      <!-- Fenced code block -->
      <pre v-else-if="block.type === 'code'" class="answer__pre"><code>{{ block.text || '' }}</code></pre>

      <!-- Horizontal rule -->
      <hr v-else-if="block.type === 'divider'" class="answer__hr" />

      <!-- Unknown / empty block: keep literal text so nothing is silently dropped -->
      <p v-else class="answer__p">{{ block.text || '' }}</p>
    </template>

    <span v-if="tailCaret" class="stream-caret stream-caret--tail" aria-hidden="true" />
  </div>
</template>

<style scoped>
.answer {
  font-family: var(--font-serif);
  font-size: 15px;
  font-weight: 400;
  line-height: 1.95;
  color: var(--ink);
  letter-spacing: 0.01em;
  overflow-wrap: anywhere;
}

.answer > :first-child {
  margin-top: 0;
}

.answer__p {
  margin: 0;
  white-space: pre-wrap;
}

.answer__p + .answer__p {
  margin-top: 9px;
}

.answer__strong {
  font-weight: 700;
  color: var(--ink);
}

.answer__code {
  padding: 1px 5px;
  border-radius: 5px;
  background: var(--paper-2);
  border: 1px solid var(--line-soft);
  font-family: var(--font-mono);
  font-size: 0.84em;
  color: var(--ink-2);
  overflow-wrap: anywhere;
}

.answer__heading {
  margin: 13px 0 3px;
  font-family: var(--font-serif);
  font-weight: 600;
  line-height: 1.5;
  letter-spacing: 0.02em;
  color: var(--ink);
}

.answer__heading--1,
.answer__heading--2 {
  font-size: 17.5px;
}

.answer__heading--3,
.answer__heading--4 {
  font-size: 15.5px;
}

.answer__li {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin-top: 5px;
}

.answer__p + .answer__li,
.answer__heading + .answer__li,
.answer__quote + .answer__li,
.answer__pre + .answer__li {
  margin-top: 9px;
}

.answer__li + .answer__p {
  margin-top: 10px;
}

.answer__marker {
  flex: none;
  min-width: 18px;
  padding-top: 2px;
  font-family: var(--font-sans);
  font-size: 12.5px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  line-height: 1.8;
  color: var(--cinnabar-ink);
  text-align: right;
  letter-spacing: 0;
}

.answer__marker--bullet {
  font-size: 13px;
  color: var(--gold-deep);
}

.answer__li-text {
  flex: 1;
  min-width: 0;
  margin: 0;
  white-space: pre-wrap;
}

.answer__quote {
  margin: 9px 0;
  padding: 2px 0 2px 13px;
  border-left: 2px solid var(--gold);
  color: var(--ink-2);
  white-space: pre-wrap;
}

.answer__pre {
  margin: 9px 0;
  padding: 11px 13px;
  border-radius: 10px;
  background: var(--forest);
  color: var(--on-forest);
  font-family: var(--font-mono);
  font-size: 12px;
  line-height: 1.7;
  overflow-x: auto;
  white-space: pre;
  scrollbar-width: thin;
}

.answer__hr {
  height: 1px;
  margin: 13px 0;
  border: 0;
  background: linear-gradient(90deg, transparent, var(--line-strong) 12%, var(--line-strong) 88%, transparent);
}

.stream-caret {
  display: inline-block;
  width: 2px;
  height: 1.05em;
  margin-left: 2px;
  vertical-align: -0.15em;
  border-radius: 1px;
  background: var(--cinnabar);
  animation: answer-blink 0.95s steps(2, start) infinite;
}

.stream-caret--tail {
  margin-top: 4px;
}

@keyframes answer-blink {
  0%,
  100% {
    opacity: 1;
  }
  50% {
    opacity: 0.15;
  }
}

@media (max-width: 560px) {
  .answer {
    font-size: 14.5px;
    line-height: 1.9;
  }

  .answer__heading--1,
  .answer__heading--2 {
    font-size: 16.5px;
  }
}
</style>

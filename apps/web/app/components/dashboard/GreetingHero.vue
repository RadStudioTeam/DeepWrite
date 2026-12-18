<script setup lang="ts">
import { computed } from 'vue'
import { ArrowRight, BookPlus, FilePlus2, MessageSquare } from 'lucide-vue-next'
import { displayName, formatChineseDate, greetingFor } from '~/utils/format'

const auth = useAuth()

const now = new Date()
const greeting = greetingFor(now)
const chineseDate = formatChineseDate(now)
const userName = computed(() => displayName(auth.user))

const QUOTES = [
  { text: '读书之法，在循序而渐进，熟读而精思。', source: '朱熹《读书之要》' },
  { text: '博学之，审问之，慎思之，明辨之，笃行之。', source: '《礼记·中庸》' },
  { text: '纸上得来终觉浅，绝知此事要躬行。', source: '陆游《冬夜读书示子聿》' },
  { text: '问渠那得清如许？为有源头活水来。', source: '朱熹《观书有感》' },
  { text: '不积跬步，无以至千里；不积小流，无以成江海。', source: '荀子《劝学》' },
  { text: '业精于勤，荒于嬉；行成于思，毁于随。', source: '韩愈《进学解》' },
  { text: '学而不思则罔，思而不学则殆。', source: '《论语·为政》' },
]

const quote = computed(() => QUOTES[now.getDate() % QUOTES.length]!)
const slipDate = computed(() => `${now.getMonth() + 1} 月 ${now.getDate()} 日`)
</script>

<template>
  <section class="hero" aria-labelledby="hero-greeting">
    <div class="hero__copy">
      <p class="eyebrow">工作台 · {{ chineseDate }}</p>
      <h1 id="hero-greeting" class="hero__title">
        {{ greeting }}，{{ userName }}<span class="hero__period">。</span>
      </h1>
      <p class="hero__lede">
        纸页已经铺好。从一份文档、一个知识库，或一个研究问题开始，让今天读到的每一页都算数。
      </p>
      <div class="hero__actions">
        <NuxtLink to="/app/docs?new=1" class="btn btn-primary btn-lg hero__cta">
          <FilePlus2 :size="17" :stroke-width="1.8" aria-hidden="true" />
          新建文档
        </NuxtLink>
        <NuxtLink to="/app/knowledge?new=1" class="btn btn-outline btn-lg hero__cta">
          <BookPlus :size="17" :stroke-width="1.8" aria-hidden="true" />
          新建知识库
        </NuxtLink>
        <NuxtLink to="/app/research" class="btn btn-ghost btn-lg hero__ghost">
          <MessageSquare :size="17" :stroke-width="1.8" aria-hidden="true" />
          问问研究助手
          <ArrowRight :size="15" :stroke-width="1.8" aria-hidden="true" />
        </NuxtLink>
      </div>
    </div>

    <aside class="hero__slip" aria-label="今日手记">
      <div class="hero__slip-head">
        <span class="hero__slip-mark" aria-hidden="true">“</span>
        <span class="hero__slip-kicker">今日手记</span>
        <span class="hero__slip-rule" aria-hidden="true" />
        <span class="hero__slip-date">{{ slipDate }}</span>
      </div>
      <blockquote class="hero__quote">{{ quote.text }}</blockquote>
      <p class="hero__source">—— {{ quote.source }}</p>
      <div class="hero__slip-foot">
        <span class="hero__slip-seal" aria-hidden="true">D.</span>
        <span>DeepWrite 手记</span>
      </div>
    </aside>
  </section>
</template>

<style scoped>
.hero {
  display: flex;
  align-items: stretch;
  justify-content: space-between;
  gap: 36px;
  margin-bottom: 28px;
}

.hero__copy {
  flex: 1;
  min-width: 0;
  padding: 6px 0 2px;
}

.hero__title {
  margin-top: 14px;
  font-family: var(--font-serif);
  font-size: clamp(31px, 3.2vw, 43px);
  font-weight: 600;
  line-height: 1.3;
  letter-spacing: 0.025em;
  color: var(--ink);
  word-break: break-word;
}

.hero__period {
  color: var(--cinnabar);
  margin-left: 1px;
}

.hero__lede {
  margin-top: 13px;
  max-width: 560px;
  font-size: 13.5px;
  line-height: 1.85;
  color: var(--ink-3);
}

.hero__actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 9px;
  margin-top: 23px;
}

.hero__cta {
  height: 44px;
  font-size: 13.5px;
  border-radius: 11px;
}

.hero__ghost {
  height: 44px;
  padding-left: 12px;
  padding-right: 11px;
  font-size: 13px;
  color: var(--ink-2);
  gap: 6px;
}

.hero__ghost:hover {
  background: rgba(34, 32, 27, 0.05);
}

.hero__ghost svg:last-child {
  transition: transform 0.18s ease;
  color: var(--ink-3);
}

.hero__ghost:hover svg:last-child {
  transform: translateX(3px);
  color: var(--cinnabar);
}

.hero__slip {
  position: relative;
  flex: none;
  width: 304px;
  align-self: center;
  padding: 19px 21px 15px;
  border-radius: 14px;
  background:
    linear-gradient(180deg, #fbf7ee 0%, #f4eddf 100%);
  border: 1px solid rgba(176, 138, 79, 0.38);
  box-shadow: 0 1px 0 rgba(255, 255, 255, 0.7) inset, 0 22px 44px -30px rgba(60, 46, 24, 0.5);
  transform: rotate(0.6deg);
  overflow: hidden;
}

.hero__slip::before {
  content: '';
  position: absolute;
  inset: 0;
  background-image: var(--grain);
  background-size: 150px 150px;
  opacity: 0.24;
  mix-blend-mode: multiply;
  pointer-events: none;
}

.hero__slip > * {
  position: relative;
  z-index: 1;
}

.hero__slip::after {
  content: '';
  position: absolute;
  top: 0;
  left: 21px;
  right: 21px;
  height: 2px;
  background: linear-gradient(90deg, var(--cinnabar) 0%, rgba(185, 74, 47, 0.25) 38%, transparent 100%);
}

.hero__slip-head {
  display: flex;
  align-items: center;
  gap: 7px;
  margin-bottom: 11px;
}

.hero__slip-mark {
  font-family: var(--font-serif);
  font-size: 26px;
  line-height: 0.6;
  color: var(--cinnabar);
  transform: translateY(4px);
}

.hero__slip-kicker {
  font-size: 9.5px;
  font-weight: 600;
  letter-spacing: 0.18em;
  color: var(--ink-3);
  white-space: nowrap;
}

.hero__slip-rule {
  flex: 1;
  height: 1px;
  background: linear-gradient(90deg, rgba(176, 138, 79, 0.4), rgba(176, 138, 79, 0));
}

.hero__slip-date {
  font-size: 9.5px;
  letter-spacing: 0.06em;
  color: var(--ink-4);
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.hero__quote {
  margin: 0;
  font-family: var(--font-serif);
  font-size: 17px;
  font-weight: 600;
  line-height: 1.72;
  letter-spacing: 0.04em;
  color: #2b2721;
}

.hero__source {
  margin-top: 7px;
  font-size: 11px;
  letter-spacing: 0.03em;
  color: var(--ink-3);
}

.hero__slip-foot {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 14px;
  padding-top: 9px;
  border-top: 1px solid rgba(34, 32, 27, 0.09);
  font-size: 9.5px;
  letter-spacing: 0.14em;
  color: var(--ink-4);
}

.hero__slip-seal {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 19px;
  height: 19px;
  border-radius: 5px;
  background: var(--cinnabar);
  color: #fbf6ec;
  font-family: var(--font-serif);
  font-size: 8px;
  font-weight: 700;
  letter-spacing: 0.02em;
}

@media (max-width: 1180px) {
  .hero__slip {
    width: 272px;
    padding: 17px 18px 13px;
  }

  .hero__quote {
    font-size: 15.5px;
  }
}

@media (max-width: 1024px) {
  .hero__slip {
    display: none;
  }

  .hero {
    margin-bottom: 22px;
  }
}

@media (max-width: 768px) {
  .hero__title {
    font-size: 28px;
  }

  .hero__lede {
    font-size: 13px;
    line-height: 1.8;
  }

  .hero__actions {
    margin-top: 18px;
    gap: 8px;
  }

  .hero__cta,
  .hero__ghost {
    height: 42px;
    padding-left: 14px;
    padding-right: 14px;
    font-size: 13px;
  }
}
</style>

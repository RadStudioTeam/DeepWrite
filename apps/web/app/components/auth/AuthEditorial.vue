<script setup lang="ts">
import { BookOpen, Feather, ShieldCheck } from 'lucide-vue-next'

const proofPoints = [
  {
    index: '01',
    title: '文献精读与知识库',
    text: '上传 PDF、Word、网页与随手笔记，自动切分并建立语义索引；每一次回答都带出处，回到原文那一页。',
  },
  {
    index: '02',
    title: '有据可依的 AI 写作',
    text: '续写、改写、润色与提纲生成，可以引用知识库中的原文，并保留每一次修改的版本，写作过程可回溯。',
  },
  {
    index: '03',
    title: '团队空间与用量透明',
    text: '按空间协作与计费，成员角色、审计日志与每一次运行的成本、耗时都清晰可查。',
  },
]
</script>

<template>
  <aside class="editorial grain grain-on-dark" aria-label="DeepWrite 产品介绍">
    <div class="editorial__glow" aria-hidden="true" />
    <div class="editorial__watermark" aria-hidden="true">D.</div>
    <span class="editorial__spine" aria-hidden="true">RESEARCH &amp; WRITING · EST. 2026</span>

    <div class="editorial__top">
      <BrandMark :size="38" tone="light" :tagline="true" wordmark-size="md" />
    </div>

    <div class="editorial__main">
      <p class="eyebrow on-dark">AI 写作 · 文献知识库 · 研究工作台</p>
      <h1 class="editorial__statement">
        研究与写作，<br />
        在<span class="editorial__accent">同一张纸上</span>发生<span class="editorial__period">。</span>
      </h1>
      <p class="editorial__lede">
        为高校教师、研究者与团队打造的一体化研究与写作工作台。把文献、笔记、对话与成稿收在同一处，让每一个观点都有据可依。
      </p>

      <ul class="editorial__proof">
        <li v-for="point in proofPoints" :key="point.index" class="proof-item">
          <span class="proof-item__index">{{ point.index }}</span>
          <div class="proof-item__body">
            <p class="proof-item__title">{{ point.title }}</p>
            <p class="proof-item__text">{{ point.text }}</p>
          </div>
        </li>
      </ul>
    </div>

    <div class="editorial__bottom">
      <div class="editorial__quote">
        <div class="editorial__quote-head">
          <span class="editorial__quote-seal" aria-hidden="true">D.</span>
          <span class="editorial__quote-kicker">DeepWrite 手记 · 01</span>
          <span class="editorial__quote-rule" aria-hidden="true" />
          <BookOpen :size="14" :stroke-width="1.6" aria-hidden="true" />
        </div>
        <p class="editorial__quote-text">好的写作，是把读过的每一页，都变成自己的句子。</p>
        <div class="editorial__quote-foot">
          <Feather :size="12" :stroke-width="1.7" aria-hidden="true" />
          <span>每一次引用，都能回到原文</span>
          <ShieldCheck :size="12" :stroke-width="1.7" aria-hidden="true" />
          <span>你的文献只属于你的空间</span>
        </div>
      </div>
      <p class="editorial__copyright">© 2026 DeepWrite · 研究与写作，在同一张纸上发生</p>
    </div>
  </aside>
</template>

<style scoped>
.editorial {
  position: relative;
  display: flex;
  flex-direction: column;
  min-height: 100vh;
  padding: 40px 52px 32px;
  overflow: hidden;
  color: var(--on-forest);
  background:
    radial-gradient(90% 60% at 0% 0%, rgba(176, 138, 79, 0.17) 0%, rgba(176, 138, 79, 0) 55%),
    radial-gradient(80% 60% at 100% 100%, rgba(185, 74, 47, 0.2) 0%, rgba(185, 74, 47, 0) 60%),
    linear-gradient(158deg, #26362e 0%, #1f2a24 44%, #141d18 100%);
}

.editorial__glow {
  position: absolute;
  top: -180px;
  right: -140px;
  width: 520px;
  height: 520px;
  border-radius: 50%;
  background: radial-gradient(circle, rgba(176, 138, 79, 0.16) 0%, rgba(176, 138, 79, 0) 68%);
  pointer-events: none;
}

.editorial__watermark {
  position: absolute;
  right: 20px;
  bottom: -96px;
  z-index: 0;
  font-family: var(--font-serif);
  font-size: clamp(300px, 34vw, 470px);
  font-weight: 700;
  line-height: 1;
  letter-spacing: -0.04em;
  color: rgba(244, 240, 232, 0.045);
  user-select: none;
  pointer-events: none;
}

.editorial__spine {
  position: absolute;
  top: 52%;
  right: 18px;
  z-index: 2;
  transform: translateY(-50%) rotate(180deg);
  writing-mode: vertical-rl;
  font-size: 9.5px;
  font-weight: 500;
  letter-spacing: 0.34em;
  color: rgba(244, 240, 232, 0.28);
  white-space: nowrap;
}

.editorial__top {
  position: relative;
  z-index: 2;
  flex: none;
}

.editorial__main {
  position: relative;
  z-index: 2;
  flex: 1;
  display: flex;
  flex-direction: column;
  justify-content: center;
  padding: 36px 0 28px;
  max-width: 560px;
}

.editorial__statement {
  margin-top: 22px;
  font-family: var(--font-serif);
  font-size: clamp(36px, 3.8vw, 54px);
  font-weight: 600;
  line-height: 1.36;
  letter-spacing: 0.03em;
  color: #f6f1e4;
  text-wrap: balance;
}

.editorial__accent {
  position: relative;
  color: #ecd9b2;
  white-space: nowrap;
}

.editorial__accent::after {
  content: '';
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0.02em;
  height: 0.5px;
  background: linear-gradient(90deg, rgba(176, 138, 79, 0), rgba(176, 138, 79, 0.7) 8%, rgba(176, 138, 79, 0.7) 92%, rgba(176, 138, 79, 0));
  opacity: 0.8;
}

.editorial__period {
  color: var(--cinnabar);
  margin-left: 2px;
}

.editorial__lede {
  margin-top: 20px;
  max-width: 470px;
  font-size: 13.5px;
  line-height: 1.95;
  color: rgba(236, 231, 219, 0.7);
  letter-spacing: 0.015em;
}

.editorial__proof {
  margin-top: 36px;
  border-top: 1px solid var(--forest-line);
  max-width: 490px;
}

.proof-item {
  display: flex;
  gap: 18px;
  padding: 15px 0 14px;
  border-bottom: 1px solid var(--forest-line);
}

.proof-item__index {
  flex: none;
  padding-top: 3px;
  font-family: var(--font-serif);
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.12em;
  color: #d9bc85;
  width: 26px;
}

.proof-item__title {
  font-family: var(--font-serif);
  font-size: 15.5px;
  font-weight: 600;
  letter-spacing: 0.04em;
  color: #f1ecdf;
  line-height: 1.4;
}

.proof-item__text {
  margin-top: 4px;
  font-size: 12px;
  line-height: 1.75;
  color: rgba(236, 231, 219, 0.58);
  max-width: 400px;
}

.editorial__bottom {
  position: relative;
  z-index: 2;
  flex: none;
  margin-top: 10px;
}

.editorial__quote {
  max-width: 384px;
  padding: 15px 18px 13px;
  border-radius: 12px;
  background: linear-gradient(180deg, #f7f2e7 0%, #f0e9da 100%);
  color: var(--ink);
  box-shadow: 0 18px 38px -18px rgba(0, 0, 0, 0.55), 0 1px 0 rgba(255, 255, 255, 0.65) inset;
  transform: rotate(-1.1deg);
  border: 1px solid rgba(176, 138, 79, 0.35);
}

.editorial__quote-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}

.editorial__quote-seal {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 6px;
  background: var(--cinnabar);
  color: #fbf6ec;
  font-family: var(--font-serif);
  font-size: 9.5px;
  font-weight: 700;
  letter-spacing: 0.02em;
}

.editorial__quote-kicker {
  font-size: 9px;
  font-weight: 600;
  letter-spacing: 0.16em;
  color: var(--ink-3);
  white-space: nowrap;
}

.editorial__quote-rule {
  flex: 1;
  height: 1px;
  background: linear-gradient(90deg, rgba(176, 138, 79, 0.45), rgba(176, 138, 79, 0));
}

.editorial__quote-head svg {
  flex: none;
  color: var(--gold-deep);
}

.editorial__quote-text {
  font-family: var(--font-serif);
  font-size: 15px;
  font-weight: 600;
  letter-spacing: 0.035em;
  line-height: 1.65;
  color: #2a2620;
}

.editorial__quote-foot {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 9px;
  padding-top: 8px;
  border-top: 1px solid rgba(34, 32, 27, 0.1);
  font-size: 10px;
  color: var(--ink-3);
  line-height: 1.5;
  flex-wrap: wrap;
}

.editorial__quote-foot svg {
  color: var(--gold-deep);
  flex: none;
}

.editorial__quote-foot svg:not(:first-child) {
  margin-left: 5px;
}

.editorial__copyright {
  margin-top: 16px;
  font-size: 10px;
  letter-spacing: 0.1em;
  color: rgba(236, 231, 219, 0.36);
}

@media (max-width: 1180px) {
  .editorial {
    padding: 34px 38px 28px;
  }

  .editorial__lede {
    font-size: 13px;
    line-height: 1.85;
  }

  .editorial__proof {
    margin-top: 26px;
  }

  .proof-item {
    padding: 12px 0 11px;
  }

  .proof-item__text {
    font-size: 11.5px;
    line-height: 1.65;
  }
}

@media (max-height: 780px) {
  .editorial {
    padding-top: 28px;
    padding-bottom: 22px;
  }

  .editorial__main {
    padding: 20px 0 16px;
  }

  .editorial__statement {
    margin-top: 14px;
  }

  .editorial__lede {
    margin-top: 12px;
  }

  .editorial__proof {
    margin-top: 18px;
  }

  .proof-item {
    padding: 10px 0 9px;
  }

  .editorial__quote {
    display: none;
  }

  .editorial__copyright {
    margin-top: 0;
  }
}
</style>

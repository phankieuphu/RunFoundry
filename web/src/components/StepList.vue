<script setup lang="ts">
import { computed } from 'vue'
import type { Attempt, Step } from '@/api/client'
import StateBadge from './StateBadge.vue'

const props = defineProps<{ steps: Step[]; attempts: Attempt[] }>()

// Attempts grouped by step index; a retried step has several.
const attemptsByStep = computed(() =>
  props.steps.map((_, index) => props.attempts.filter((attempt) => attempt.step === index)),
)
</script>

<template>
  <article v-for="(step, index) in steps" :key="step.id">
    <header>
      <strong>{{ step.id }}</strong>
      <span class="muted"> · {{ step.provider }}</span>
      <span v-if="step.timeout" class="muted"> · timeout {{ step.timeout }}</span>
    </header>
    <p v-if="attemptsByStep[index]!.length === 0" class="muted">Pending</p>
    <section v-for="(attempt, n) in attemptsByStep[index]" :key="n">
      <p>
        <StateBadge :state="attempt.state" />
        <span v-if="attemptsByStep[index]!.length > 1" class="muted"> attempt {{ n + 1 }}</span>
        <span v-if="attempt.state === 'running'" aria-busy="true"></span>
      </p>
      <pre v-if="attempt.output">{{ attempt.output }}</pre>
      <pre v-if="attempt.error" class="error">{{ attempt.error }}</pre>
    </section>
  </article>
</template>

<style scoped>
.error {
  border-left: 3px solid #b91c1c;
}
</style>

<script setup lang="ts">
import type { RunState } from '@/api/client'

defineProps<{ state: RunState | 'pending' }>()
</script>

<template>
  <mark :class="['state', state]">{{ state }}</mark>
</template>

<style scoped>
.state {
  border-radius: 999px;
  padding: 0.1rem 0.55rem;
  font-weight: 500;
  font-size: 0.85em;
  color: #fff;
  background: #6b7280;
}
.running {
  background: #2563eb;
}
.succeeded {
  background: #15803d;
}
.failed {
  background: #b91c1c;
}
.interrupted {
  background: #b45309;
}
</style>

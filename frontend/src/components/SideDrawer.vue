<script setup lang="ts">
import { onUnmounted, watch } from 'vue'
import AppIcon from './AppIcon.vue'

// Side panel for create/edit forms: keeps the list visible behind it, closes
// on Esc or backdrop click, full width on phones.
const props = defineProps<{ open: boolean; title: string; subtitle?: string; closeLabel: string }>()
const emit = defineEmits<{ close: [] }>()
const titleId = `drawer-${Math.random().toString(36).slice(2, 9)}`

function onKey(event: KeyboardEvent) {
  if (event.key === 'Escape') emit('close')
}
watch(() => props.open, (open) => {
  if (open) window.addEventListener('keydown', onKey)
  else window.removeEventListener('keydown', onKey)
  document.documentElement.classList.toggle('drawer-open', open)
}, { immediate: true })
onUnmounted(() => {
  window.removeEventListener('keydown', onKey)
  document.documentElement.classList.remove('drawer-open')
})
</script>

<template>
  <Teleport to="body">
    <Transition name="drawer">
      <div v-if="open" class="drawer-backdrop" @mousedown.self="emit('close')">
        <aside class="drawer" role="dialog" aria-modal="true" :aria-labelledby="titleId">
          <header class="drawer-head">
            <div>
              <h2 :id="titleId">{{ title }}</h2>
              <p v-if="subtitle">{{ subtitle }}</p>
            </div>
            <button class="icon-button" type="button" :aria-label="closeLabel" :title="closeLabel" @click="emit('close')"><AppIcon name="x" /></button>
          </header>
          <div class="drawer-body"><slot /></div>
        </aside>
      </div>
    </Transition>
  </Teleport>
</template>

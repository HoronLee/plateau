<script setup lang="ts">
import { Icon } from '@iconify/vue'

defineProps<{
  name: string
}>()
</script>

<template>
  <Icon :icon="name" class="iconify" />
</template>

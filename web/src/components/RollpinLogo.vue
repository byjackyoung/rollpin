<script setup lang="ts">
defineProps<{
  size?: number
}>()
</script>

<template>
  <svg
    :width="size ?? 32"
    :height="size ?? 32"
    viewBox="0 0 64 64"
    fill="none"
    aria-hidden="true"
  >
    <defs>
      <linearGradient id="rp-orbit-bg" x1="6" y1="4" x2="58" y2="60" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stop-color="#3B82F6" />
        <stop offset="100%" stop-color="#4338CA" />
      </linearGradient>
    </defs>
    <rect x="2" y="2" width="60" height="60" rx="16" fill="url(#rp-orbit-bg)" />
    <rect
      x="2.75"
      y="2.75"
      width="58.5"
      height="58.5"
      rx="15.25"
      stroke="#FFFFFF"
      stroke-opacity="0.18"
      stroke-width="1.5"
    />
    <path
      d="M 16 32 A 16 16 0 0 1 44.26 21.72"
      stroke="#FFFFFF"
      stroke-width="6.5"
      stroke-linecap="round"
    />
    <path
      d="M 48 32 A 16 16 0 0 1 19.74 42.28"
      stroke="#93C5FD"
      stroke-width="6.5"
      stroke-linecap="round"
    />
    <circle cx="32" cy="32" r="5.5" fill="#FFFFFF" />
  </svg>
</template>

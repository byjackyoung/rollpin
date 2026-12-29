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
      <linearGradient id="rp-bui-mark" x1="6" y1="4" x2="58" y2="60" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stop-color="#3B82F6" />
        <stop offset="100%" stop-color="#2563EB" />
      </linearGradient>
    </defs>
    <rect x="2" y="2" width="60" height="60" rx="16" fill="url(#rp-bui-mark)" />
    <rect
      x="2.75"
      y="2.75"
      width="58.5"
      height="58.5"
      rx="15.25"
      stroke="#FFFFFF"
      stroke-opacity="0.22"
      stroke-width="1.5"
    />
    <path
      d="M44.5 23.5A15 15 0 1 0 47 32"
      stroke="#FFFFFF"
      stroke-width="5.5"
      stroke-linecap="round"
    />
    <path
      d="M44.5 16.5V24H37"
      stroke="#FFFFFF"
      stroke-width="4.5"
      stroke-linecap="round"
      stroke-linejoin="round"
    />
    <circle cx="32" cy="32" r="5.5" fill="#FFFFFF" />
  </svg>
</template>

<script setup lang="ts">
defineProps<{
  size?: number
}>()
</script>

<template>
  <svg
    :width="size ?? 36"
    :height="size ?? 36"
    viewBox="0 0 64 64"
    fill="none"
    aria-hidden="true"
  >
    <defs>
      <linearGradient id="rp-mark-shell" x1="8" y1="6" x2="56" y2="58" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stop-color="#292825" />
        <stop offset="100%" stop-color="#141412" />
      </linearGradient>
      <linearGradient id="rp-mark-ring" x1="16" y1="14" x2="48" y2="50" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stop-color="#FAF7F2" />
        <stop offset="100%" stop-color="#CBC5B9" />
      </linearGradient>
      <linearGradient id="rp-mark-pin" x1="25" y1="25" x2="39" y2="39" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stop-color="#FF7A3D" />
        <stop offset="100%" stop-color="#DB450F" />
      </linearGradient>
    </defs>
    <!-- Machined anodized collar -->
    <rect
      x="2"
      y="2"
      width="60"
      height="60"
      rx="14"
      fill="url(#rp-mark-shell)"
      stroke="#3F3D38"
      stroke-width="1.5"
    />
    <rect
      x="3.5"
      y="3.5"
      width="57"
      height="57"
      rx="12.5"
      stroke="#FFFFFF"
      stroke-opacity="0.08"
      stroke-width="1"
    />
    <!-- ISO-8752 slotted spring roll-pin profile -->
    <path
      d="M44.7 19.3 A18 18 0 1 0 49.4 36.7"
      stroke="url(#rp-mark-ring)"
      stroke-width="6.5"
      stroke-linecap="butt"
    />
    <!-- Signal-vermilion spring-slot key -->
    <path
      d="M45.8 26.8 L51.4 24.4"
      stroke="#FF6A2B"
      stroke-width="3.2"
      stroke-linecap="round"
    />
    <!-- Locked core pin -->
    <circle cx="32" cy="32" r="7.5" fill="url(#rp-mark-pin)" />
    <circle cx="30" cy="30" r="2.2" fill="#FFF8F2" fill-opacity="0.45" />
  </svg>
</template>

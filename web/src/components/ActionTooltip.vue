<script setup lang="ts">
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'

/**
 * Wraps one icon-only control (its default slot, usually a Button) so that its
 * label appears as a tooltip on hover and on keyboard focus. The control keeps
 * its own aria-label as its accessible name; the tooltip is for sighted users.
 */
defineProps<{ label: string }>()
</script>

<template>
  <TooltipProvider :delay-duration="300">
    <Tooltip>
      <TooltipTrigger as-child>
        <slot />
      </TooltipTrigger>
      <TooltipContent>{{ label }}</TooltipContent>
    </Tooltip>
  </TooltipProvider>
</template>

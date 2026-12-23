<script setup lang="ts">
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'

/**
 * Wraps one icon-only control (its default slot, usually a Button) so that its
 * label appears as a tooltip on hover and on keyboard focus. The control keeps
 * its own aria-label as its accessible name; the tooltip is for sighted users.
 *
 * The tooltip lies over the row above, so it lets clicks through. Closing a
 * slide-over returns focus to the button that opened it, which must not leave
 * the tooltip open for someone using a mouse: only keyboard focus shows it.
 */
defineProps<{ label: string }>()
</script>

<template>
  <TooltipProvider :delay-duration="300" disable-hoverable-content ignore-non-keyboard-focus>
    <Tooltip>
      <TooltipTrigger as-child>
        <slot />
      </TooltipTrigger>
      <TooltipContent class="pointer-events-none">{{ label }}</TooltipContent>
    </Tooltip>
  </TooltipProvider>
</template>

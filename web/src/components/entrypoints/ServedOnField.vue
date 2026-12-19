<script setup lang="ts">
import type { Entrypoint } from '@/api/client'
import { FormControl, FormField, FormItem, FormLabel, FormMessage } from '@/components/ui/form'
import { toggleEntrypointId } from '@/entrypoints/schema'

// The "Served on" choice of a Proxy or Redirection Host. It renders inside the
// host form (its FormFields share the form's state) and is hidden when there are
// no extra entrypoints: the host then stays on the default ports.
defineProps<{ entrypoints: Entrypoint[] }>()
</script>

<template>
  <div v-if="entrypoints.length > 0" class="space-y-3" data-testid="served-on">
    <p class="text-sm font-medium">Served on</p>
    <FormField v-slot="{ value, handleChange }" name="defaultEntrypoint">
      <FormItem class="flex items-center gap-3">
        <FormControl>
          <input
            type="checkbox"
            class="border-input size-4 rounded"
            :checked="value"
            @change="handleChange(($event.target as HTMLInputElement).checked)"
          />
        </FormControl>
        <FormLabel>Default (ports 80/443)</FormLabel>
      </FormItem>
    </FormField>
    <FormField v-slot="{ value, handleChange }" name="entrypointIds">
      <FormItem class="space-y-2">
        <label v-for="ep in entrypoints" :key="ep.id" class="flex items-center gap-3 text-sm">
          <input
            type="checkbox"
            class="border-input size-4 rounded"
            :checked="(value as number[]).includes(ep.id)"
            @change="
              handleChange(
                toggleEntrypointId(
                  value as number[],
                  ep.id,
                  ($event.target as HTMLInputElement).checked,
                ),
              )
            "
          />
          <span>
            {{ ep.name }}
            <span class="text-muted-foreground">({{ ep.bindIp || 'all interfaces' }})</span>
          </span>
        </label>
        <FormMessage />
      </FormItem>
    </FormField>
  </div>
</template>

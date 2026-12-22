<script setup lang="ts">
import type { Entrypoint } from '@/api/client'
import { FormControl, FormField, FormItem, FormMessage } from '@/components/ui/form'
import { toggleEntrypointId } from '@/entrypoints/schema'

// The "Served on" choice of a Proxy or Redirection Host: every entrypoint, the
// "default" one a new Panel starts with included, as a checkbox. It renders
// inside the host form (its FormField shares the form's state). A host needs at
// least one; with none in the table there is nothing to choose, and it says so.
defineProps<{ entrypoints: Entrypoint[] }>()

const ports = (ep: Entrypoint) =>
  ep.httpPort === null ? `HTTPS ${ep.httpsPort}` : `HTTP ${ep.httpPort}, HTTPS ${ep.httpsPort}`
</script>

<template>
  <div class="space-y-3" data-testid="served-on">
    <p class="text-sm font-medium">Served on</p>
    <FormField v-slot="{ value, handleChange }" name="entrypointIds">
      <FormItem class="space-y-2">
        <p
          v-if="entrypoints.length === 0"
          class="text-muted-foreground text-sm"
          data-testid="no-entrypoints"
        >
          There are no entrypoints. Add one under Settings, Entrypoints first.
        </p>
        <label v-for="ep in entrypoints" :key="ep.id" class="flex items-center gap-3 text-sm">
          <FormControl>
            <input
              type="checkbox"
              class="border-input size-4 shrink-0 rounded"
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
          </FormControl>
          <span class="min-w-0">
            {{ ep.name }}
            <span class="text-muted-foreground">
              ({{ ep.bindIp || 'all interfaces' }}, {{ ports(ep) }})
            </span>
          </span>
        </label>
        <FormMessage />
      </FormItem>
    </FormField>
  </div>
</template>

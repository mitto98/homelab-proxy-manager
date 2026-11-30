<script setup lang="ts">
import ResolversTab from '@/components/certificates/ResolversTab.vue'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
</script>

<template>
  <!-- Issued and custom certificates add their own tabs in later slices. -->
  <Tabs default-value="resolvers">
    <TabsList aria-label="Certificates">
      <TabsTrigger value="resolvers">Resolvers</TabsTrigger>
    </TabsList>
    <TabsContent value="resolvers" class="pt-4">
      <ResolversTab />
    </TabsContent>
  </Tabs>
</template>

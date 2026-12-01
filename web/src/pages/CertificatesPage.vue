<script setup lang="ts">
import CustomTab from '@/components/certificates/CustomTab.vue'
import ResolversTab from '@/components/certificates/ResolversTab.vue'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
</script>

<template>
  <!-- Issued certificates add their own tab in a later slice. -->
  <Tabs default-value="resolvers">
    <TabsList aria-label="Certificates">
      <TabsTrigger value="resolvers">Resolvers</TabsTrigger>
      <TabsTrigger value="custom">Custom</TabsTrigger>
    </TabsList>
    <TabsContent value="resolvers" class="pt-4">
      <ResolversTab />
    </TabsContent>
    <TabsContent value="custom" class="pt-4">
      <CustomTab />
    </TabsContent>
  </Tabs>
</template>

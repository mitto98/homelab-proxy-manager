<script setup lang="ts">
import AuthoritiesTab from '@/components/certificates/AuthoritiesTab.vue'
import CustomTab from '@/components/certificates/CustomTab.vue'
import IssuedTab from '@/components/certificates/IssuedTab.vue'
import ResolversTab from '@/components/certificates/ResolversTab.vue'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
</script>

<template>
  <Tabs default-value="resolvers">
    <TabsList aria-label="Certificates">
      <TabsTrigger value="resolvers">Resolvers</TabsTrigger>
      <TabsTrigger value="custom">Custom</TabsTrigger>
      <TabsTrigger value="authorities">Authorities</TabsTrigger>
      <TabsTrigger value="issued">Issued</TabsTrigger>
    </TabsList>
    <TabsContent value="resolvers" class="pt-4">
      <ResolversTab />
    </TabsContent>
    <TabsContent value="custom" class="pt-4">
      <CustomTab />
    </TabsContent>
    <TabsContent value="authorities" class="pt-4">
      <AuthoritiesTab />
    </TabsContent>
    <TabsContent value="issued" class="pt-4">
      <IssuedTab />
    </TabsContent>
  </Tabs>
</template>

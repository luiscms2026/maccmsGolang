<!-- cmsadmin 内容管理父级路由页面：承载 actors/… 等子页的 <router-view>。 -->
<template>
  <div class="cmsadmin-holder">
    <router-view v-slot="{ Component }">
      <transition mode="out-in" name="el-fade-in-linear">
        <keep-alive :include="routerStore.keepAliveRouters">
          <div>
            <component :is="Component" />
          </div>
        </keep-alive>
      </transition>
    </router-view>
  </div>
</template>

<script setup>
  defineOptions({
    name: 'CmsAdminHolder'
  })
  import { useRouterStore } from '@/pinia/modules/router'
  const routerStore = useRouterStore()
</script>

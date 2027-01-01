<template>
  <BaseDialog :show="show" :title="t('vip.title')" width="normal" @close="emit('close')">
    <div class="space-y-4 text-sm text-gray-600 dark:text-dark-300">
      <div class="rounded-xl bg-primary-50 p-4 dark:bg-primary-900/20">
        <div class="flex flex-wrap items-center justify-between gap-2 font-semibold text-primary-700 dark:text-primary-300">
          <h4 class="text-base sm:text-lg">{{ t('vip.discountTitle') }}</h4>
          <span class="rounded-full bg-primary-100 px-2 py-1 text-xs dark:bg-primary-900/50">{{ statusText }}</span>
        </div>
        <p class="mt-2">{{ t('vip.billingScope') }}</p>
        <p class="mt-2 text-gray-800 dark:text-gray-200">{{ t('vip.discountExample') }}</p>
      </div>

      <div>
        <p class="font-medium text-gray-900 dark:text-white">{{ t('vip.eligibilityTitle') }}</p>
        <ul class="mt-2 list-disc space-y-1 pl-5">
          <li>{{ t('vip.redeemedBalanceRule', { amount: redeemedBalanceThreshold }) }}</li>
          <li>{{ t('vip.manualReview') }}</li>
        </ul>
        <p v-if="eligibility" class="mt-3 text-xs text-gray-500 dark:text-dark-400">
          {{ t('vip.progress', { amount: formatAmount(eligibility.total_redeemed_balance) }) }}
        </p>
      </div>

      <p v-if="user?.vip_requested_at && !user.vip_enabled" class="rounded-lg bg-amber-50 p-3 text-amber-700 dark:bg-amber-900/20 dark:text-amber-300">
        {{ t('vip.pending') }}
      </p>

      <button
        v-if="user && !user.vip_enabled && !user.vip_requested_at"
        type="button"
        class="btn btn-primary w-full"
        :disabled="submitting || !eligibility?.eligible"
        @click="requestVip"
      >
        {{ submitting ? t('vip.submitting') : t('vip.request') }}
      </button>
      <p v-if="user && !user.vip_enabled && !user.vip_requested_at && eligibility && !eligibility.eligible" class="text-xs text-gray-500 dark:text-dark-400">
        {{ t('vip.notEligible', { amount: redeemedBalanceThreshold }) }}
      </p>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from './BaseDialog.vue'
import { useAppStore, useAuthStore } from '@/stores'
import { userAPI } from '@/api/user'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ (event: 'close'): void }>()
const { t } = useI18n()
const authStore = useAuthStore()
const appStore = useAppStore()
const submitting = ref(false)
const redeemedBalanceThreshold = 500
const user = computed(() => authStore.user)
const eligibility = computed(() => user.value?.vip_eligibility ?? null)
const statusText = computed(() => {
  if (user.value?.vip_enabled) return t('vip.approved')
  if (user.value?.vip_requested_at) return t('vip.reviewing')
  return t('vip.notActivated')
})
const formatAmount = (value: number) => value.toLocaleString(undefined, { maximumFractionDigits: 2 })

watch(() => props.show, (visible) => {
  if (visible && authStore.user) {
    authStore.refreshUser().catch(() => undefined)
  }
})

async function requestVip() {
  submitting.value = true
  try {
    await userAPI.requestVIP()
    await authStore.refreshUser()
    appStore.showSuccess(t('vip.requested'))
  } catch (error: any) {
    appStore.showError(error?.message || t('vip.requestFailed'))
  } finally {
    submitting.value = false
  }
}
</script>

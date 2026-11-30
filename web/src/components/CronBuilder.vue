<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Clock } from '@element-plus/icons-vue'

const props = defineProps<{
  modelValue: string
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', val: string): void
}>()

type CycleType = 'hourly' | 'every_n_hours' | 'daily' | 'weekly' | 'monthly'

const cycle = ref<CycleType>('daily')
const everyHours = ref(4)
const weekday = ref(0)
const dayOfMonth = ref(1)
const hour = ref(3)
const minute = ref(0)

const minuteOptions = [0, 5, 10, 15, 20, 30, 45]
const hourIntervals = [2, 3, 4, 6, 8, 12]
const weekdayNames = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']

const generatedCron = computed(() => {
  switch (cycle.value) {
    case 'hourly':
      return `${minute.value} * * * *`
    case 'every_n_hours':
      return `${minute.value} */${everyHours.value} * * *`
    case 'daily':
      return `${minute.value} ${hour.value} * * *`
    case 'weekly':
      return `${minute.value} ${hour.value} * * ${weekday.value}`
    case 'monthly':
      return `${minute.value} ${hour.value} ${dayOfMonth.value} * *`
  }
})

const previewText = computed(() => {
  const mm = String(minute.value).padStart(2, '0')
  const hh = String(hour.value).padStart(2, '0')
  switch (cycle.value) {
    case 'hourly':
      return `每小时第 ${mm} 分`
    case 'every_n_hours':
      return `每隔 ${everyHours.value} 小时（第 ${mm} 分）`
    case 'daily':
      return `每天 ${hh}:${mm}`
    case 'weekly':
      return `每${weekdayNames[weekday.value]} ${hh}:${mm}`
    case 'monthly':
      return `每月 ${dayOfMonth.value} 日 ${hh}:${mm}`
  }
})

function syncFromCron(cronStr: string) {
  const parts = cronStr.trim().split(/\s+/)
  if (parts.length !== 5) return
  const [m, h, dom, , dow] = parts
  const mNum = Number(m)
  if (!Number.isNaN(mNum)) minute.value = mNum

  if (h === '*' && dom === '*' && dow === '*') {
    cycle.value = 'hourly'
  } else if (h.startsWith('*/') && dom === '*' && dow === '*') {
    const step = Number(h.slice(2))
    if (!Number.isNaN(step) && step > 0) everyHours.value = step
    cycle.value = 'every_n_hours'
  } else if (dow !== '*') {
    const dNum = Number(dow)
    if (!Number.isNaN(dNum) && dNum >= 0 && dNum <= 6) weekday.value = dNum
    const hNum = Number(h)
    if (!Number.isNaN(hNum)) hour.value = hNum
    cycle.value = 'weekly'
  } else if (dom !== '*') {
    const domNum = Number(dom)
    if (!Number.isNaN(domNum) && domNum >= 1 && domNum <= 31) dayOfMonth.value = domNum
    const hNum = Number(h)
    if (!Number.isNaN(hNum)) hour.value = hNum
    cycle.value = 'monthly'
  } else {
    const hNum = Number(h)
    if (!Number.isNaN(hNum)) hour.value = hNum
    cycle.value = 'daily'
  }
}

watch(
  () => props.modelValue,
  (val) => {
    if (val && val !== generatedCron.value) {
      syncFromCron(val)
    }
  },
  { immediate: true },
)

watch(
  generatedCron,
  (val) => {
    emit('update:modelValue', val)
  },
  { immediate: true },
)
</script>

<template>
  <div class="sub-box" style="padding: 12px 14px; margin-bottom: 0;">
    <div style="display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 10px;">
      <div style="display: flex; align-items: center; flex-wrap: wrap; gap: 8px;">
        <el-select v-model="cycle" style="width: 130px;">
          <el-option label="每小时" value="hourly" />
          <el-option label="每隔 N 小时" value="every_n_hours" />
          <el-option label="每天" value="daily" />
          <el-option label="每周" value="weekly" />
          <el-option label="每月" value="monthly" />
        </el-select>

        <el-select v-if="cycle === 'every_n_hours'" v-model="everyHours" style="width: 120px;">
          <el-option v-for="n in hourIntervals" :key="n" :label="`每 ${n} 小时`" :value="n" />
        </el-select>

        <el-select v-if="cycle === 'weekly'" v-model="weekday" style="width: 110px;">
          <el-option v-for="(name, idx) in weekdayNames" :key="idx" :label="`每${name}`" :value="idx" />
        </el-select>

        <el-select v-if="cycle === 'monthly'" v-model="dayOfMonth" style="width: 120px;">
          <el-option v-for="d in 28" :key="d" :label="`每月 ${d} 日`" :value="d" />
        </el-select>

        <el-select v-if="cycle === 'daily' || cycle === 'weekly' || cycle === 'monthly'" v-model="hour" style="width: 100px;">
          <el-option v-for="h in 24" :key="h - 1" :label="`${String(h - 1).padStart(2, '0')} 时`" :value="h - 1" />
        </el-select>

        <el-select v-model="minute" style="width: 100px;">
          <el-option v-for="m in minuteOptions" :key="m" :label="`${String(m).padStart(2, '0')} 分`" :value="m" />
        </el-select>
      </div>

      <el-tag type="primary" effect="dark" round>
        <el-icon style="vertical-align: -2px; margin-right: 4px;"><Clock /></el-icon>
        将在：{{ previewText }}
      </el-tag>
    </div>
  </div>
</template>

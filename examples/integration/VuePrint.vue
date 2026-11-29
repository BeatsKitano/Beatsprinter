<script setup lang="ts">
import { onMounted, onUnmounted, ref } from "vue";
import { connectPrintForm } from "./print-form";

// 挂载后才能取得表单 DOM，卸载时释放此次绑定及后台刷新。
const props = defineProps<{ sampleURL?: string }>();
const form = ref<HTMLFormElement | null>(null);
let disconnect: (() => void) | undefined;
onMounted(() => {
  if (form.value) disconnect = connectPrintForm(form.value, props.sampleURL);
});
onUnmounted(() => disconnect?.());
</script>

<template>
  <form ref="form">
    <label>打印机 <select name="printer"></select></label>
    <button name="print" type="submit" disabled>打印测试页</button>
    <button name="retry" type="button" disabled>按原任务号重试</button>
    <button name="lookup" type="button">查询回执</button>
    <output name="receipt" aria-live="polite"></output>
  </form>
</template>

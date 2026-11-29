"use client";
import { useEffect, useRef } from "react";
import { connectPrintForm } from "./print-form";

// 仅在浏览器挂载后连接助手。Effect 返回的函数会撤销监听并停止状态刷新。
export default function ReactPrint({ sampleURL }: { sampleURL?: string }) {
  const form = useRef<HTMLFormElement>(null);
  useEffect(() => {
    if (form.current) return connectPrintForm(form.current, sampleURL);
  }, [sampleURL]);

  return (
    <form ref={form}>
      <label>打印机 <select name="printer" /></label>
      <button name="print" type="submit" disabled>打印测试页</button>
      <button name="retry" type="button" disabled>按原任务号重试</button>
      <button name="lookup" type="button">查询回执</button>
      <output name="receipt" aria-live="polite" />
    </form>
  );
}

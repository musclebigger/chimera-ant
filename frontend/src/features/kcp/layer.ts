import type { Layer } from "@/features/kcp/api"

/** Why there is nothing to look at in the layer yet, or at all; undefined once there is. */
export function nothingYet(l: Layer): { title: string; detail: string } | undefined {
  if (l.layer !== "none" && l.layer !== "empty") return undefined
  if (!l.going) return { title: "没有语义产出", detail: "这份提交的题都已结束，没有留下任何语义版本。" }
  return {
    title: "等待首次构建",
    detail:
      l.layer === "none"
        ? "这份提交的知识库还没有建立。建立并有了语义版本后，这里会自动显示。"
        : "这份提交的知识库已经建立，还没有提交过语义版本。有了第一个版本后，这里会自动显示。",
  }
}

/** What is known of the version the Evaluation's answer read, in words. */
export function answerRead(l: Layer): string {
  if (l.answer_read === null) return "未知"
  return l.answer_read === 0 ? "无（回答时语义层还是空的）" : `v${l.answer_read}`
}

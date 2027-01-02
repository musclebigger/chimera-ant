import type { Kind, Spec } from "@/api/types"
import { topicName } from "@/features/assemblies/collaboration"

// The instances the space an assembly runs as provides itself (Kind.space),
// and the topics Semantic Agents hear their receipts on, by the convention of
// backend/agents/semanticagents.

const changesTopic = "changes"
const receiptsPrefix = "receipts."

/** The instances of a spec that its space provides. An assembly holding any runs only as that space. */
export function spaceInstances(spec: Spec, kinds: Record<string, Kind>): string[] {
  return Object.keys(spec.harnesses).filter((name) => kinds[spec.harnesses[name].kind]?.space)
}

/**
 * Where the topics of receipts do not match the instances. Topics keep their
 * names when an instance is renamed or removed, and neither publishing nor the
 * start of the service checks this: the space refuses a member without its own
 * topic of receipts only once it runs.
 */
export function receiptProblems(spec: Spec): string[] {
  const topics = spec.collaboration.topics ?? {}
  const out: string[] = []
  for (const [topic, { subscribers }] of Object.entries(topics)) {
    if (!topic.startsWith(receiptsPrefix)) continue
    const member = topic.slice(receiptsPrefix.length)
    if (!(member in spec.harnesses)) {
      out.push(`话题 ${topic} 没有对应的实例 ${member}：实例改名或删除后，话题名不会跟着改。`)
    } else if (subscribers.length !== 1 || subscribers[0] !== member) {
      out.push(`话题 ${topic} 应该由 ${member} 订阅，也只由它订阅。`)
    }
  }
  for (const member of topics[changesTopic]?.publishers ?? []) {
    if (receiptsPrefix + member in topics) continue
    out.push(
      topicName.test(member)
        ? `${member} 往话题 ${changesTopic} 发布变更请求，但没有听回执的话题 ${receiptsPrefix}${member}。`
        : `${member} 往话题 ${changesTopic} 发布变更请求，但它的名字不能写进回执话题名：请改成只用 a-z、0-9、_、. 和 - 的名字。`,
    )
  }
  return out
}

import { Link, useParams } from "react-router"

import { NotFound } from "@/components/not-found"
import { PageHeader } from "@/components/page-header"

const components = [
  { name: "协作", module: "collaboration", configuration: "在组装中选择协作方式和实例之间的关系。" },
  { name: "Agent 执行器", module: "harness", configuration: "在组装的 Agent 实例里选择执行器类型和模型。" },
  { name: "编排", module: "orchestrator", configuration: "在组装中设置并发和重试，在测试运行中查看执行状态。" },
  { name: "权限", module: "permission", configuration: "在组装的 Agent 实例里设置文件与数仓访问权限。" },
  { name: "Prompt", module: "prompt", configuration: "管理可复用片段，在组装的 Agent 实例里引用。", path: "/components/prompts" },
  { name: "工作区", module: "workspace", configuration: "在组装中指定工作区路径。" },
]

export function ComponentsPage() {
  const { module } = useParams()
  if (module) {
    const component = components.find((item) => item.module === module && !item.path)
    if (!component) return <NotFound />
    return (
      <PageHeader
        title={component.name}
        description={component.configuration}
        actions={<Link className="text-sm underline underline-offset-4" to="/assemblies">打开组装列表</Link>}
      />
    )
  }

  return (
    <>
      <PageHeader title="组件" description="组装调用这些后端组件来配置和运行 Agent。" />
      <ul className="divide-y rounded-lg border bg-background">
        {components.map(({ name, module, configuration, path }) => (
          <li key={module} className="grid gap-1 px-4 py-3 sm:grid-cols-[14rem_1fr] sm:gap-4">
            <span className="font-medium">
              <Link className="underline underline-offset-4" to={path ?? `/components/${module}`}>
                {path ? "Prompt 片段" : name}
              </Link>
              <code className="ml-2 text-xs text-muted-foreground">{module}</code>
            </span>
            <span className="text-sm text-muted-foreground">{configuration}</span>
          </li>
        ))}
      </ul>
    </>
  )
}

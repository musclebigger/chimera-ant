import { createBrowserRouter, Navigate } from "react-router"

import { Layout } from "@/components/layout"
import { NotFound } from "@/components/not-found"
import { AssembliesPage } from "@/features/assemblies/assemblies-page"
import { AssemblyPage } from "@/features/assemblies/assembly-page"
import { NewAssemblyPage } from "@/features/assemblies/new-assembly-page"
import { ComponentsPage } from "@/features/components/components-page"
import { DeploymentPage } from "@/features/deployments/deployment-page"
import { DeploymentsPage } from "@/features/deployments/deployments-page"
import { EvaluationPage } from "@/features/evaluations/evaluation-page"
import { EvaluationKcpPage } from "@/features/kcp/evaluation-kcp"
import { GraphPage } from "@/features/kcp/graph-page"
import { KcpLayout } from "@/features/kcp/kcp-layout"
import { ObjectPage } from "@/features/kcp/object-page"
import { PromptsPage } from "@/features/prompts/prompts-page"
import { TaskBoardPage } from "@/features/taskboard/taskboard-page"
import type { RouteHandle } from "@/lib/workspace"

export const router = createBrowserRouter([
  {
    path: "/",
    element: <Layout />,
    children: [
      { index: true, element: <Navigate to="/assemblies" replace /> },
      { path: "assemblies", element: <AssembliesPage /> },
      { path: "assemblies/new", element: <NewAssemblyPage /> },
      { path: "assemblies/:id", element: <AssemblyPage /> },
      { path: "deployments", element: <DeploymentsPage /> },
      { path: "deployments/:id", element: <DeploymentPage /> },
      { path: "taskboard", element: <TaskBoardPage /> },
      { path: "evaluations/:id", element: <EvaluationPage /> },
      { path: "components", element: <ComponentsPage /> },
      { path: "components/prompts", element: <PromptsPage /> },
      { path: "components/:module", element: <ComponentsPage /> },
      { path: "prompts", element: <Navigate to="/components/prompts" replace /> },
      {
        path: "kcp",
        element: <KcpLayout />,
        children: [
          { index: true, element: <GraphPage />, handle: { workspace: true } satisfies RouteHandle },
          { path: "objects/:kind", element: <ObjectPage /> },
        ],
      },
      {
        path: "evaluations/:id/kcp",
        element: <EvaluationKcpPage />,
        children: [
          { index: true, element: <GraphPage />, handle: { workspace: true } satisfies RouteHandle },
          { path: "objects/:kind", element: <ObjectPage /> },
        ],
      },
      { path: "*", element: <NotFound /> },
    ],
  },
])

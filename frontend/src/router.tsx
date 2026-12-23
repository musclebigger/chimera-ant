import { createBrowserRouter, Navigate } from "react-router"

import { Layout } from "@/components/layout"
import { NotFound } from "@/components/not-found"
import { AssembliesPage } from "@/features/assemblies/assemblies-page"
import { AssemblyPage } from "@/features/assemblies/assembly-page"
import { NewAssemblyPage } from "@/features/assemblies/new-assembly-page"
import { ComponentsPage } from "@/features/components/components-page"
import { DeploymentPage } from "@/features/deployments/deployment-page"
import { DeploymentsPage } from "@/features/deployments/deployments-page"
import { CorrectionsPage } from "@/features/kcp/corrections-page"
import { DiffPage } from "@/features/kcp/diff-page"
import { GraphPage } from "@/features/kcp/graph-page"
import { KcpLayout } from "@/features/kcp/kcp-layout"
import { ObjectPage } from "@/features/kcp/object-page"
import { ObjectsPage } from "@/features/kcp/objects-page"
import { OverviewPage } from "@/features/kcp/overview-page"
import { RunsPage } from "@/features/kcp/runs-page"
import { PromptsPage } from "@/features/prompts/prompts-page"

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
      { path: "components", element: <ComponentsPage /> },
      { path: "components/prompts", element: <PromptsPage /> },
      { path: "components/:module", element: <ComponentsPage /> },
      { path: "prompts", element: <Navigate to="/components/prompts" replace /> },
      {
        path: "kcp",
        element: <KcpLayout />,
        children: [
          { index: true, element: <OverviewPage /> },
          { path: "graph", element: <GraphPage /> },
          { path: "objects", element: <ObjectsPage /> },
          { path: "objects/:kind/*", element: <ObjectPage /> },
          { path: "diff", element: <DiffPage /> },
          { path: "corrections", element: <CorrectionsPage /> },
          { path: "runs", element: <RunsPage /> },
        ],
      },
      { path: "*", element: <NotFound /> },
    ],
  },
])

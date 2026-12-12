import { createBrowserRouter, Navigate } from "react-router"

import { Layout } from "@/components/layout"
import { NotFound } from "@/components/not-found"
import { AssembliesPage } from "@/features/assemblies/assemblies-page"
import { AssemblyPage } from "@/features/assemblies/assembly-page"
import { NewAssemblyPage } from "@/features/assemblies/new-assembly-page"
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
      { path: "prompts", element: <PromptsPage /> },
      { path: "*", element: <NotFound /> },
    ],
  },
])

import { Link } from "react-router"

import { Button } from "@/components/ui/button"

export function NotFound() {
  return (
    <div className="py-24 text-center">
      <div className="text-lg font-medium">页面不存在</div>
      <Button asChild variant="link">
        <Link to="/assemblies">回到组装列表</Link>
      </Button>
    </div>
  )
}

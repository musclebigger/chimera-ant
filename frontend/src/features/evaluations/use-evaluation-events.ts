import { useEffect, useState } from "react"
import { initialWatch, watchEvaluation } from "./watch"

export function useEvaluationEvents(id: string) {
  const [state, setState] = useState(() => initialWatch(id))
  useEffect(() => watchEvaluation(id, setState), [id])
  return state.id === id ? state : initialWatch(id)
}

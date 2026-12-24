import type { PipelineRunState } from "@plateau/api/plateau/devops/v1"

export const runStates: readonly PipelineRunState[] = [
  "PIPELINE_RUN_STATE_RUNNING",
  "PIPELINE_RUN_STATE_QUEUED",
  "PIPELINE_RUN_STATE_SUCCEEDED",
  "PIPELINE_RUN_STATE_FAILED",
  "PIPELINE_RUN_STATE_CANCELLED",
  "PIPELINE_RUN_STATE_TIMED_OUT",
]

export interface RunFilters {
  ref?: string
  state?: PipelineRunState
}

export interface ProjectRunFilters extends RunFilters {
  app?: string
}

export interface ApplicationPipelineFilters extends RunFilters {
  pipeline?: string
}

function optionalText(value: unknown) {
  return typeof value === "string" ? value.trim() || undefined : undefined
}

function runFilters(search: Record<string, unknown>): RunFilters {
  return {
    ref: optionalText(search.ref),
    state: runStates.find((state) => state === search.state),
  }
}

export function projectRunFilters(search: Record<string, unknown>): ProjectRunFilters {
  return { ...runFilters(search), app: optionalText(search.app) }
}

export function applicationPipelineFilters(search: Record<string, unknown>): ApplicationPipelineFilters {
  return { ...runFilters(search), pipeline: optionalText(search.pipeline) }
}

import { Link, useNavigate } from "@tanstack/react-router"
import { ArrowLeft } from "lucide-react"
import { toast } from "sonner"
import type { CreateServiceRequest, UpdateServiceRequest } from "@plateau/api/plateau/cloudrun/v1"
import { ServiceName } from "@plateau/api/plateau/cloudrun/v1/service.crud"

import { PageHeader } from "@/components/brand/console-brand-mark"
import { useLocations, useService, useServiceWriter } from "../api"
import { ServiceForm } from "./service-form"
import { RequestError } from "./status-badges"

interface DeployProps {
  projectId: string
  initialLocationId?: string
  serviceName?: string
  focusField?: string
}

export function DeployService({ projectId, initialLocationId, serviceName, focusField }: DeployProps) {
  const navigate = useNavigate()
  const locations = useLocations(projectId)
  const writer = useServiceWriter(projectId)
  const source = useService(serviceName)

  function toService(name: string) {
    const { service: serviceId, location: locationId } = ServiceName.parse(name)
    return navigate({
      to: "/projects/$projectId/cloudrun/$locationId/services/$serviceId",
      params: { projectId, locationId, serviceId },
    })
  }

  async function submit(request: CreateServiceRequest | UpdateServiceRequest) {
    const result = "parent" in request ? await writer.create(request) : await writer.update(request)
    toast.success(serviceName ? "服务配置已提交。" : "服务已创建。")
    await toService(result.name!)
  }

  return (
    <div className="min-w-0 space-y-5">
      <PageHeader title={serviceName ? "部署" : "部署容器"} />
      <Link to="/projects/$projectId/cloudrun" params={{ projectId }}
        className="inline-flex items-center gap-1.5 text-sm text-brand hover:underline">
        <ArrowLeft className="size-4" />Cloud Run
      </Link>
      {locations.isError && <RequestError error={locations.error} retry={locations.refetch} />}
      {source.isError && <RequestError error={source.error} retry={source.refetch} />}
      {(locations.isLoading || source.isLoading) && <p role="status">正在加载配置…</p>}
      {locations.data?.length === 0 && <p role="status">暂无可用区域。</p>}
      {locations.data && locations.data.length > 0 && (!serviceName || source.data?.template) && (
        <ServiceForm
          locations={locations.data}
          initialLocationId={initialLocationId}
          focusField={focusField}
          service={source.data}
          writable={writer.writable && locations.isSuccess && (!serviceName || (source.isSuccess && !!source.data.etag))}
          onCancel={() => serviceName ? toService(serviceName) : navigate({
            to: "/projects/$projectId/cloudrun", params: { projectId },
          })}
          onSubmit={submit}
        />
      )}
    </div>
  )
}

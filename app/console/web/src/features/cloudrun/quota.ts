import type { Container } from "@plateau/api/plateau/cloudrun/v1"
import type { Location } from "@plateau/api/plateau/location/v1"
import { LocationName } from "@plateau/api/plateau/location/v1/location.crud"

const cpuPresets = [100, 250, 500, 1000, 2000, 4000, 8000, 16000]
const mib = 1024 ** 2
const memoryPresets = [128, 256, 512, 1024, 2048, 4096, 8192, 16384, 32768].map((size) => size * mib)

export function availableLocations(locations: Location[], projectId: string) {
  return locations.flatMap((location) => {
    if (!location.name) return []
    const parts = LocationName.tryParse(location.name)
    if (!parts || parts.project !== projectId || LocationName.containsWildcard(parts)) return []
    if (location.locationId && location.locationId !== parts.location) return []
    return [{ ...location, locationId: parts.location, name: location.name }]
  })
}

function quantityOptions(
  presets: number[],
  min: number | undefined,
  max: number | undefined,
  format: (value: number) => string,
  defaultValue?: string,
  existing?: string
) {
  const options = new Set(presets
    .filter((value) => value >= (min ?? 0) && value <= (max ?? Infinity))
    .map(format))
  if (defaultValue) options.add(defaultValue)
  if (existing) options.add(existing)
  return { defaultValue, options: [...options] }
}

export function locationQuota(location?: Location, existing?: Container) {
  const metadata = location?.metadata ?? {}
  function integer(key: string, min = 0) {
    const raw = metadata[key]?.trim()
    const value = Number(raw)
    return raw && Number.isSafeInteger(value) && value >= min ? value : undefined
  }
  function range(min: number, defaultKey: string, maxKey: string) {
    return { min, max: integer(maxKey, min), defaultValue: integer(defaultKey, min) }
  }
  return {
    cpu: quantityOptions(
      cpuPresets, integer("min_cpu_milli"), integer("max_cpu_milli"),
      (milli) => String(milli / 1000), metadata.default_cpu?.trim() || undefined, existing?.cpu
    ),
    memory: quantityOptions(
      memoryPresets, integer("min_memory_bytes"), integer("max_memory_bytes"),
      (bytes) => bytes < 1024 * mib ? `${bytes / mib}Mi` : `${bytes / (1024 * mib)}Gi`,
      metadata.default_memory?.trim() || undefined, existing?.memory
    ),
    minInstanceCount: range(0, "default_min_instance_count", "max_min_instance_count"),
    maxInstanceCount: range(1, "default_max_instance_count", "max_instance_count"),
    maxInstanceRequestConcurrency: range(1, "default_max_concurrency", "max_concurrency"),
    timeoutSeconds: range(1, "default_timeout_seconds", "max_timeout_seconds"),
  }
}

export type LocationQuota = ReturnType<typeof locationQuota>

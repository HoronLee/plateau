package biz

import "time"

const (
	// ProductCloudRun is the platform capability whitelist identifier for CloudRun regional clusters.
	ProductCloudRun = "cloudrun"

	// UserContainerName is the single tenant container name enforced across Knative translation and log streaming.
	UserContainerName = "user-container"

	// DefaultRegistryServer is the fallback Docker registry auth server when RegistryAuth.server is omitted.
	DefaultRegistryServer = "https://index.docker.io/v1/"

	DefaultContainerPort       int32 = 8080
	DefaultRevisionPageSize    int32 = 50
	MaxRevisionPageSize        int32 = 1000
	DefaultLogTailLines        int32 = 100
	MaxLogTailLines            int32 = 2000
	MaxLogSinceSeconds         int32 = 86400
	MaxLogStreamPods                 = 5
	MaxServiceEvents                 = 100
	MaxServiceIDLength               = 30
	MaxTrafficTagLength              = 15
	MaxDisplayNameRunes              = 64
	MaxDescriptionRunes              = 512
	MinMaxInstanceCount        int32 = 1
	MinConcurrency             int32 = 1
	MinTimeoutSeconds          int32 = 1
	MaxProbeInitialDelaySec    int32 = 240
	MinProbePeriodOrTimeoutSec int32 = 1
	MaxProbePeriodOrTimeoutSec int32 = 240
	MinProbeFailureThreshold   int32 = 1
	MaxProbeFailureThreshold   int32 = 10

	rollbackCleanupTimeout = 10 * time.Second
)

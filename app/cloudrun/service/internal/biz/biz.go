// Package biz implements CloudRun domain validation, defaults, consistency orchestration, and repository contracts.
package biz

import "github.com/google/wire"

const (
	// ProductCloudRun is the platform capability whitelist identifier for CloudRun regional clusters.
	ProductCloudRun = "cloudrun"

	// UserContainerName is the single tenant container name enforced across Knative translation and log streaming.
	UserContainerName = "user-container"

	// DefaultRegistryServer is the default Docker Hub v1 auth server key when registry_auth.server is omitted.
	DefaultRegistryServer = "https://index.docker.io/v1/"

	DefaultCPU                       = "0.5"
	DefaultMemory                    = "512Mi"
	DefaultContainerPort       int32 = 8080
	DefaultMinInstanceCount    int32 = 0
	DefaultMaxInstanceCount    int32 = 10
	DefaultMaxConcurrency      int32 = 80
	DefaultTimeoutSeconds      int32 = 300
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
	MinCPUMilli                int64 = 100
	MaxCPUMilli                int64 = 4000
	MinMemoryBytes             int64 = 128 * 1024 * 1024
	MaxMemoryBytes             int64 = 8 * 1024 * 1024 * 1024
	MaxMinInstanceCount        int32 = 20
	MinMaxInstanceCount        int32 = 1
	MaxMaxInstanceCount        int32 = 100
	MinConcurrency             int32 = 1
	MaxConcurrency             int32 = 1000
	MinTimeoutSeconds          int32 = 1
	MaxTimeoutSeconds          int32 = 600
	MaxProbeInitialDelaySec    int32 = 240
	MinProbePeriodOrTimeoutSec int32 = 1
	MaxProbePeriodOrTimeoutSec int32 = 240
	MinProbeFailureThreshold   int32 = 1
	MaxProbeFailureThreshold   int32 = 10
)

// ProviderSet wires CloudRun domain use cases.
var ProviderSet = wire.NewSet(
	NewServiceUsecase,
	NewRevisionUsecase,
)

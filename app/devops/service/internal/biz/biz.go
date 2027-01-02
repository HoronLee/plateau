// Package biz implements domain validation and usecases for the stateless DevOps control plane.
package biz

import "github.com/google/wire"

// ProviderSet wires DevOps domain usecases and token signing helpers.
var ProviderSet = wire.NewSet(
	NewOCITokenSigner,
	NewOCITokenUsecase,
	NewRepoConnUsecase,
	NewEnvUsecase,
	NewApplicationUsecase,
	NewPipelineUsecase,
	NewPipelineRunUsecase,
	NewArtifactUsecase,
	NewDeploymentUsecase,
)

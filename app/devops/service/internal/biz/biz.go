// Package biz implements domain validation and usecases for the stateless DevOps control plane.
package biz

import "github.com/google/wire"

// ProviderSet wires DevOps domain usecases.
var ProviderSet = wire.NewSet(
	NewRepoConnUsecase,
	NewApplicationUsecase,
	NewPipelineUsecase,
	NewPipelineRunUsecase,
)

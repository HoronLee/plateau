// Package service implements gRPC and HTTP transport adapters for plateau.devops.v1 services.
package service

import "github.com/google/wire"

// ProviderSet wires DevOps transport service handlers.
var ProviderSet = wire.NewSet(
	NewOCITokenService,
	NewLocationService,
	NewRepoConnService,
	NewEnvService,
	NewApplicationService,
	NewPipelineService,
	NewPipelineRunService,
	NewArtifactService,
	NewDeploymentService,
)

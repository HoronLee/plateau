// Package service implements gRPC and HTTP RPC handlers for plateau.cloudrun.v1.
package service

import "github.com/google/wire"

// ProviderSet wires all CloudRun RPC service handlers.
var ProviderSet = wire.NewSet(
	NewLocationService,
	NewServiceService,
	NewRevisionService,
)

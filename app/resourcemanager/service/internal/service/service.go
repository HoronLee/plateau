// Package service implements gRPC and HTTP RPC handlers for plateau.resourcemanager.v1.
package service

import "github.com/google/wire"

// ProviderSet wires all ResourceManager RPC service handlers.
var ProviderSet = wire.NewSet(
	NewOrganizationService,
	NewProjectService,
	NewMembershipService,
	NewServiceAccountService,
)

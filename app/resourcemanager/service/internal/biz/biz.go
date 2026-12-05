// Package biz implements domain use cases, authorization policies, and repository contracts for resourcemanager.service.
package biz

import "github.com/google/wire"

// ProviderSet wires all ResourceManager domain use cases.
var ProviderSet = wire.NewSet(
	NewOrganizationUsecase,
	NewProjectUsecase,
	NewMembershipUsecase,
	NewServiceAccountUsecase,
)

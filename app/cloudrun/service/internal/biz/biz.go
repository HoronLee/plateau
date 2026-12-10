// Package biz implements CloudRun domain validation, defaults, consistency orchestration, and repository contracts.
package biz

import "github.com/google/wire"

// ProviderSet wires CloudRun domain use cases.
var ProviderSet = wire.NewSet(
	NewServiceUsecase,
	NewRevisionUsecase,
)

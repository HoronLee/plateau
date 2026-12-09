// Package lro implements Plateau's Layer-2 strongly typed Long-Running Operation
// runtime (zero google.protobuf.Any), backed by PostgreSQL/SQLite persistence,
// Layer-1 infra/asynq task execution, and Redis Pub/Sub SSE streaming.
package lro

import (
	"fmt"
	"strings"

	lrov1 "github.com/HoronLee/plateau/api/gen/go/plateau/lro/v1"
	"go.einride.tech/aip/resourcename"
)

const (
	// GlobalScope is the canonical scope value for top-level operations/{operation} resources.
	GlobalScope = "global"

	projectPattern         = "projects/{project}"
	projectLocationPattern = "projects/{project}/locations/{location}"

	patternLocationOp = "projects/{project}/locations/{location}/operations/{operation}"
	patternProjectOp  = "projects/{project}/operations/{operation}"
	patternGlobalOp   = "operations/{operation}"

	statePending   = "PENDING"
	stateRunning   = "RUNNING"
	stateSucceeded = "SUCCEEDED"
	stateFailed    = "FAILED"
	stateCancelled = "CANCELLED"
)

// PatternMode selects which of the three Operation resource-name patterns a service exposes.
type PatternMode uint8

const (
	// PatternProjectLocation exposes "projects/{project}/locations/{location}/operations/{operation}".
	PatternProjectLocation PatternMode = iota + 1
	// PatternProject exposes "projects/{project}/operations/{operation}".
	PatternProject
	// PatternGlobal exposes "operations/{operation}" with empty ListOperationsRequest.parent.
	PatternGlobal
)

// IsTerminalState reports whether state is SUCCEEDED, FAILED, or CANCELLED.
func IsTerminalState(state lrov1.OperationState) bool {
	switch state {
	case lrov1.OperationState_OPERATION_STATE_SUCCEEDED,
		lrov1.OperationState_OPERATION_STATE_FAILED,
		lrov1.OperationState_OPERATION_STATE_CANCELLED:
		return true
	default:
		return false
	}
}

func isTerminalStorageState(state string) bool {
	return state == stateSucceeded || state == stateFailed || state == stateCancelled
}

func stateToStorage(state lrov1.OperationState) (string, error) {
	switch state {
	case lrov1.OperationState_OPERATION_STATE_PENDING:
		return statePending, nil
	case lrov1.OperationState_OPERATION_STATE_RUNNING:
		return stateRunning, nil
	case lrov1.OperationState_OPERATION_STATE_SUCCEEDED:
		return stateSucceeded, nil
	case lrov1.OperationState_OPERATION_STATE_FAILED:
		return stateFailed, nil
	case lrov1.OperationState_OPERATION_STATE_CANCELLED:
		return stateCancelled, nil
	default:
		return "", fmt.Errorf("unsupported OperationState %v", state)
	}
}

func stateFromStorage(raw string) (lrov1.OperationState, error) {
	switch raw {
	case statePending:
		return lrov1.OperationState_OPERATION_STATE_PENDING, nil
	case stateRunning:
		return lrov1.OperationState_OPERATION_STATE_RUNNING, nil
	case stateSucceeded:
		return lrov1.OperationState_OPERATION_STATE_SUCCEEDED, nil
	case stateFailed:
		return lrov1.OperationState_OPERATION_STATE_FAILED, nil
	case stateCancelled:
		return lrov1.OperationState_OPERATION_STATE_CANCELLED, nil
	default:
		return lrov1.OperationState_OPERATION_STATE_UNSPECIFIED, fmt.Errorf("unknown stored operation state %q", raw)
	}
}

// ValidateScope verifies that scope is "global", "projects/{project}", or
// "projects/{project}/locations/{location}" with concrete non-wildcard segments.
func ValidateScope(scope string) error {
	if scope == GlobalScope {
		return nil
	}
	if _, _, ok := parseProjectLocationScope(scope); ok {
		return nil
	}
	if _, ok := parseProjectScope(scope); ok {
		return nil
	}
	return lrov1.ErrorLroErrorReasonInvalidOperationScope("invalid operation scope %q", scope)
}

// FormatOperationName formats the canonical AIP resource name for (scope, opID).
func FormatOperationName(scope, opID string) (string, error) {
	if scope == GlobalScope {
		return lrov1.NewOperationNameForOperations(opID).Format()
	}
	if project, location, ok := parseProjectLocationScope(scope); ok {
		return lrov1.NewOperationNameForProjectsLocationsOperations(project, location, opID).Format()
	}
	if project, ok := parseProjectScope(scope); ok {
		return lrov1.NewOperationNameForProjectsOperations(project, opID).Format()
	}
	return "", lrov1.ErrorLroErrorReasonInvalidOperationScope("invalid operation scope %q", scope)
}

func parseScopedOperationName(mode PatternMode, rawName string) (scope string, opID string, err error) {
	parsed, parseErr := lrov1.ParseOperationName(rawName)
	if parseErr != nil || parsed.ContainsWildcard() {
		return "", "", lrov1.ErrorLroErrorReasonInvalidOperationScope("invalid operation name %q", rawName)
	}
	switch mode {
	case PatternProjectLocation:
		if parsed.Pattern() != patternLocationOp {
			return "", "", lrov1.ErrorLroErrorReasonInvalidOperationScope("operation name %q does not match regional pattern", rawName)
		}
		return resourcename.Sprint(projectLocationPattern, parsed.Project, parsed.Location), parsed.Operation, nil
	case PatternProject:
		if parsed.Pattern() != patternProjectOp {
			return "", "", lrov1.ErrorLroErrorReasonInvalidOperationScope("operation name %q does not match project pattern", rawName)
		}
		return resourcename.Sprint(projectPattern, parsed.Project), parsed.Operation, nil
	case PatternGlobal:
		if parsed.Pattern() != patternGlobalOp {
			return "", "", lrov1.ErrorLroErrorReasonInvalidOperationScope("operation name %q does not match global pattern", rawName)
		}
		return GlobalScope, parsed.Operation, nil
	default:
		return "", "", lrov1.ErrorLroErrorReasonInvalidOperationScope("unsupported pattern mode %d", mode)
	}
}

func parseScopedParent(mode PatternMode, parent string) (scope string, collection string, err error) {
	switch mode {
	case PatternProjectLocation:
		if _, _, ok := parseProjectLocationScope(parent); !ok {
			return "", "", lrov1.ErrorLroErrorReasonInvalidOperationScope("parent %q must match %s", parent, projectLocationPattern)
		}
		return parent, parent + "/operations", nil
	case PatternProject:
		if _, ok := parseProjectScope(parent); !ok {
			return "", "", lrov1.ErrorLroErrorReasonInvalidOperationScope("parent %q must match %s", parent, projectPattern)
		}
		return parent, parent + "/operations", nil
	case PatternGlobal:
		if parent != "" {
			return "", "", lrov1.ErrorLroErrorReasonInvalidOperationScope("global ListOperations does not accept non-empty parent %q", parent)
		}
		return GlobalScope, "operations", nil
	default:
		return "", "", lrov1.ErrorLroErrorReasonInvalidOperationScope("unsupported pattern mode %d", mode)
	}
}

func parseProjectScope(raw string) (string, bool) {
	var project string
	return project, scanConcreteScope(raw, projectPattern, &project)
}

func parseProjectLocationScope(raw string) (string, string, bool) {
	var project, location string
	return project, location, scanConcreteScope(raw, projectLocationPattern, &project, &location)
}

func scanConcreteScope(raw, pattern string, dst ...*string) bool {
	if raw == "" || strings.HasPrefix(raw, "/") || strings.HasSuffix(raw, "/") || !resourcename.Match(pattern, raw) {
		return false
	}
	if err := resourcename.Sscan(raw, pattern, dst...); err != nil {
		return false
	}
	for _, p := range dst {
		if !validConcreteSegment(*p) {
			return false
		}
	}
	return true
}

func validConcreteSegment(seg string) bool {
	return seg != "" && seg != resourcename.Wildcard && !strings.Contains(seg, "/") && !resourcename.Segment(seg).IsVariable()
}

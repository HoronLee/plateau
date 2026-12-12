package openfga

import (
	"context"
	"fmt"

	security "github.com/HoronLee/plateau/security"
	authzpb "github.com/Servora-Kit/servora/api/go/servora/security/authz/v1"
	servoraauthz "github.com/Servora-Kit/servora/security/authz"
	"github.com/Servora-Kit/servora/transport/rules"
)

const maxBatchCheckItems = 50

// NewOperationFilter builds a batch permission filter for static-target RPC operations
// (used by MCP tools/list discovery to hide unauthorized static-resource tools).
//
// Unconfigured operations default to false. AUTHZ_MODE_NONE and dynamic target
// (resource_id_field / resource_name) operations return true so call-time Server
// middleware evaluates concrete request payloads.
// Static resource_id operations are deduplicated and checked via Authorizer.BatchCheck.
func NewOperationFilter(
	authorizer *Authorizer,
	opts ...rules.Option[*authzpb.AuthzRule],
) func(ctx context.Context, actor security.Actor, operations []string) (map[string]bool, error) {
	if !validAuthorizer(authorizer) {
		panic("openfga authz: authorizer is invalid")
	}
	ruleTable := rules.New(opts...)
	return func(ctx context.Context, actor security.Actor, operations []string) (map[string]bool, error) {
		if !actor.Valid() || actor.Type == security.ActorTypeAnonymous {
			return nil, fmt.Errorf("%w: authenticated actor is required", ErrUnauthenticated)
		}
		if len(operations) == 0 {
			return map[string]bool{}, nil
		}

		allowed, pending, pendingOps := servoraauthz.ClassifyStaticOperations(ruleTable, operations)
		if len(pending) == 0 {
			return allowed, nil
		}

		batch := make([]Request, len(pending))
		for i, item := range pending {
			batch[i] = Request{
				Actor:        actor,
				Action:       item.Action,
				ResourceType: item.ResourceType,
				ResourceID:   item.ResourceID,
			}
		}

		results := make([]bool, 0, len(batch))
		for start := 0; start < len(batch); start += maxBatchCheckItems {
			end := min(start+maxBatchCheckItems, len(batch))
			chunkRes, err := authorizer.BatchCheck(ctx, batch[start:end])
			if err != nil {
				return nil, err
			}
			results = append(results, chunkRes...)
		}
		for op, idx := range pendingOps {
			allowed[op] = results[idx]
		}
		return allowed, nil
	}
}

package openfga

import (
	"context"
	"fmt"
	"strings"

	authzpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authz/v1"
	security "github.com/HoronLee/plateau/security"
)

const maxBatchCheckItems = 50

type tupleKey struct {
	action       string
	resourceType string
	resourceID   string
}

// NewOperationFilter builds a batch permission filter for static-target RPC operations
// (used by MCP tools/list discovery to hide unauthorized static-resource tools).
//
// Unconfigured operations default to false. AUTHZ_MODE_NONE and dynamic target
// (resource_id_field / resource_name) operations return true so call-time Server
// middleware evaluates concrete request payloads.
// Static resource_id operations are deduplicated and checked via Authorizer.BatchCheck.
func NewOperationFilter(
	authorizer *Authorizer,
	opts ...security.RulesOption[*authzpb.AuthzRule],
) func(ctx context.Context, actor security.Actor, operations []string) (map[string]bool, error) {
	if !validAuthorizer(authorizer) {
		panic("openfga authz: authorizer is invalid")
	}
	rules := security.NewRules(opts...)
	return func(ctx context.Context, actor security.Actor, operations []string) (map[string]bool, error) {
		if !actor.Valid() || actor.Type == security.ActorTypeAnonymous {
			return nil, fmt.Errorf("%w: authenticated actor is required", ErrUnauthenticated)
		}
		allowed := make(map[string]bool, len(operations))
		if len(operations) == 0 {
			return allowed, nil
		}

		indexByTuple := make(map[tupleKey]int)
		pendingOps := make(map[string]int)
		var batch []Request

		for _, op := range operations {
			rule := rules[op]
			if rule == nil {
				allowed[op] = false
				continue
			}
			switch rule.GetMode() {
			case authzpb.AuthzMode_AUTHZ_MODE_NONE:
				allowed[op] = true
			case authzpb.AuthzMode_AUTHZ_MODE_REQUIRED:
				switch target := rule.GetTarget().(type) {
				case *authzpb.AuthzRule_ResourceIdField:
					allowed[op] = strings.TrimSpace(target.ResourceIdField) != "" &&
						target.ResourceIdField == strings.TrimSpace(target.ResourceIdField)
				case *authzpb.AuthzRule_ResourceName:
					_, _, _, err := resolveResourceNameRuleTarget(target.ResourceName)
					allowed[op] = err == nil
				case *authzpb.AuthzRule_ResourceId:
					if strings.TrimSpace(target.ResourceId) == "" || target.ResourceId != strings.TrimSpace(target.ResourceId) {
						allowed[op] = false
						continue
					}
					key := tupleKey{
						action:       rule.GetAction(),
						resourceType: rule.GetResourceType(),
						resourceID:   target.ResourceId,
					}
					idx, exists := indexByTuple[key]
					if !exists {
						idx = len(batch)
						indexByTuple[key] = idx
						batch = append(batch, Request{
							Actor:        actor,
							Action:       key.action,
							ResourceType: key.resourceType,
							ResourceID:   key.resourceID,
						})
					}
					pendingOps[op] = idx
				default:
					allowed[op] = false
				}
			default:
				allowed[op] = false
			}
		}

		if len(batch) == 0 {
			return allowed, nil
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

package data

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/HoronLee/plateau/app/identity/service/internal/biz"
	identityconf "github.com/HoronLee/plateau/app/identity/service/internal/conf/gen"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/authz/openfga"
)

type groupMappingRule struct {
	resourceType string
	relations    []string
	firstMatch   bool
}

// NewGroupsResolver builds a config-driven OpenFGA OIDC "groups" claim resolver.
// Each static OAuth client declares the OpenFGA (resource_type, relations) mappings
// it consumes, keeping Identity free of downstream product-specific hardcoding.
func NewGroupsResolver(config *identityconf.OIDC, authorizer *openfga.Authorizer) (biz.OIDCGroupsResolver, error) {
	if config == nil {
		return nil, fmt.Errorf("OIDC configuration is nil")
	}
	byClient := make(map[string][]groupMappingRule)
	for _, clientCfg := range config.GetClients() {
		mappings := clientCfg.GetGroupMappings()
		if len(mappings) == 0 {
			continue
		}
		clientID := strings.TrimSpace(clientCfg.GetClientId())
		if clientID == "" {
			return nil, fmt.Errorf("OIDC group_mappings requires a non-empty client_id")
		}
		if !clientCfg.GetTrusted() {
			return nil, fmt.Errorf("OIDC client %q: group_mappings is only allowed for trusted clients", clientID)
		}
		if !slices.Contains(clientCfg.GetAllowedScopes(), biz.OIDCScopeGroups) {
			return nil, fmt.Errorf("OIDC client %q: group_mappings requires %q in allowed_scopes", clientID, biz.OIDCScopeGroups)
		}
		rules := make([]groupMappingRule, 0, len(mappings))
		for idx, m := range mappings {
			resType := strings.TrimSpace(m.GetResourceType())
			if resType == "" {
				return nil, fmt.Errorf("OIDC client %q: group_mappings[%d].resource_type is required", clientID, idx)
			}
			rels := make([]string, 0, len(m.GetRelations()))
			for _, rawRel := range m.GetRelations() {
				rel := strings.TrimSpace(rawRel)
				if rel == "" {
					return nil, fmt.Errorf("OIDC client %q: group_mappings[%d].relations contains empty entry", clientID, idx)
				}
				if !slices.Contains(rels, rel) {
					rels = append(rels, rel)
				}
			}
			if len(rels) == 0 {
				return nil, fmt.Errorf("OIDC client %q: group_mappings[%d].relations must not be empty", clientID, idx)
			}
			rules = append(rules, groupMappingRule{
				resourceType: resType,
				relations:    rels,
				firstMatch:   m.GetFirstMatch(),
			})
		}
		byClient[clientID] = rules
	}

	return func(ctx context.Context, userID, clientID string) ([]string, error) {
		rules := byClient[clientID]
		if len(rules) == 0 || authorizer == nil {
			return []string{}, nil
		}
		actor := security.Actor{Type: security.ActorTypeHuman, ID: userID}
		groupSet := make(map[string]struct{})
		for _, rule := range rules {
			var matchedIDs map[string]struct{}
			if rule.firstMatch {
				matchedIDs = make(map[string]struct{})
			}
			for _, rel := range rule.relations {
				ids, err := authorizer.ListAllowed(ctx, actor, rel, rule.resourceType)
				if err != nil {
					return nil, fmt.Errorf("list %s#%s for %s: %w", rule.resourceType, rel, clientID, err)
				}
				for _, id := range ids {
					if id == "" {
						continue
					}
					if matchedIDs != nil {
						if _, seen := matchedIDs[id]; seen {
							continue
						}
						matchedIDs[id] = struct{}{}
					}
					groupSet[openfga.RelationGroup(rule.resourceType, id, rel)] = struct{}{}
				}
			}
		}
		groups := make([]string, 0, len(groupSet))
		for g := range groupSet {
			groups = append(groups, g)
		}
		slices.Sort(groups)
		return groups, nil
	}, nil
}

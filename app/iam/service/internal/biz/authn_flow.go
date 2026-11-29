package biz

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"

	authnpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/authn/v1"
	iamconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/conf/v1"
	userpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/user/v1"
	"google.golang.org/protobuf/proto"
)

// AuthPolicy defines factor satisfaction for extensible multi-factor authentication evaluation.
type AuthPolicy interface {
	Satisfied(completedAMR []string) (satisfied bool, available []authnpb.AuthFactorMethod)
}

type primaryFactorAuthPolicy struct{}

func (primaryFactorAuthPolicy) Satisfied(completedAMR []string) (bool, []authnpb.AuthFactorMethod) {
	if slices.Contains(completedAMR, AMRPassword) || slices.Contains(completedAMR, AMRFederated) {
		return true, nil
	}
	return false, []authnpb.AuthFactorMethod{authnpb.AuthFactorMethod_AUTH_FACTOR_METHOD_PASSWORD}
}

// DefaultAuthPolicy returns the primary factor policy accepting password or federated authentication.
func DefaultAuthPolicy() AuthPolicy {
	return primaryFactorAuthPolicy{}
}

// ResolveAuthFlowTTLs validates and extracts auth_flow.ttl and auth_flow.step_ttl without mutating config.
func ResolveAuthFlowTTLs(config *iamconfpb.IAM) (time.Duration, time.Duration, error) {
	if config == nil {
		return 0, 0, fmt.Errorf("authentication config is nil")
	}
	cloned := proto.CloneOf(config)
	if cloned.AuthFlow == nil {
		cloned.AuthFlow = &iamconfpb.AuthFlow{}
	}
	if err := cloned.AuthFlow.Apply(); err != nil {
		return 0, 0, fmt.Errorf("authentication config: %w", err)
	}
	if err := cloned.GetAuthFlow().GetTtl().CheckValid(); err != nil {
		return 0, 0, fmt.Errorf("authentication config auth_flow.ttl: %w", err)
	}
	if err := cloned.GetAuthFlow().GetStepTtl().CheckValid(); err != nil {
		return 0, 0, fmt.Errorf("authentication config auth_flow.step_ttl: %w", err)
	}
	ttl := cloned.GetAuthFlow().GetTtl().AsDuration()
	stepTTL := cloned.GetAuthFlow().GetStepTtl().AsDuration()
	if ttl <= 0 {
		return 0, 0, fmt.Errorf("authentication config: auth_flow.ttl must be positive")
	}
	if stepTTL <= 0 {
		return 0, 0, fmt.Errorf("authentication config: auth_flow.step_ttl must be positive")
	}
	if stepTTL > ttl {
		return 0, 0, fmt.Errorf("authentication config: auth_flow.step_ttl (%s) must not exceed auth_flow.ttl (%s)", stepTTL, ttl)
	}
	return ttl, stepTTL, nil
}

// EvaluateFlowProgress computes the next AuthFlow Proto stage from completed AMR values, factor policy, and required actions.
func EvaluateFlowProgress(completedAMR []string, policy AuthPolicy, remainingActions []userpb.UserRequiredAction) *authnpb.AuthFlow {
	normalizedAMR := NormalizeAMR(completedAMR)
	if ok, methods := policy.Satisfied(normalizedAMR); !ok {
		return &authnpb.AuthFlow{
			State:            authnpb.AuthFlowState_AUTH_FLOW_STATE_AUTHENTICATE,
			AvailableMethods: slices.Clone(methods),
			CompletedAmr:     normalizedAMR,
		}
	}
	if len(remainingActions) > 0 {
		cloned := slices.Clone(remainingActions)
		return &authnpb.AuthFlow{
			State:                    authnpb.AuthFlowState_AUTH_FLOW_STATE_REQUIRED_ACTION,
			CompletedAmr:             normalizedAMR,
			RemainingRequiredActions: cloned,
			NextRequiredAction:       cloned[0],
		}
	}
	return &authnpb.AuthFlow{
		State:        authnpb.AuthFlowState_AUTH_FLOW_STATE_COMPLETED,
		CompletedAmr: normalizedAMR,
	}
}

// NormalizeAMR deduplicates and deterministically sorts RFC 8176 authentication method references.
func NormalizeAMR(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// BuildContinueURL formats the browser continuation target once primary authentication and required actions finish.
func BuildContinueURL(oidcRequestID string) string {
	if oidcRequestID != "" {
		return "/authorize/callback?id=" + url.QueryEscape(oidcRequestID)
	}
	return "/account/"
}

func buildOIDCCancelRedirectURI(rawRedirectURI, state, issuer string) (string, error) {
	parsed, err := url.Parse(rawRedirectURI)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" {
		return "", fmt.Errorf("parse OIDC cancel redirect URI: %w", err)
	}
	query := parsed.Query()
	query.Set("error", "access_denied")
	if state != "" {
		query.Set("state", state)
	}
	query.Set("iss", issuer)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func isTerminalFlowStatus(status string) bool {
	switch status {
	case AuthFlowStatusCompleted, AuthFlowStatusCancelled, AuthFlowStatusReset:
		return true
	default:
		return false
	}
}

func isInactiveLoginError(err error) bool {
	return errors.Is(err, ErrUnauthenticated) ||
		errors.Is(err, ErrNotFound) ||
		errors.Is(err, ErrSessionRevoked) ||
		errors.Is(err, ErrUserDisabled) ||
		errors.Is(err, ErrUserNotActive) ||
		errors.Is(err, ErrRequiredActionPending)
}

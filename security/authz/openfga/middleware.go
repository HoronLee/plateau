package openfga

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	authzpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authz/v1"
	securityerrorspb "github.com/HoronLee/plateau/api/gen/go/plateau/security/errors/v1"
	security "github.com/HoronLee/plateau/security"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/transport"
	fgasdk "github.com/openfga/go-sdk"
	fgaclient "github.com/openfga/go-sdk/client"
	"go.einride.tech/aip/resourcename"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Server constructs OpenFGA-specific route authorization middleware.
func Server(authorizer *Authorizer, opts ...security.RulesOption[*authzpb.AuthzRule]) middleware.Middleware {
	if !validAuthorizer(authorizer) {
		panic("openfga authz: authorizer is invalid")
	}
	rules := security.NewRules(opts...)
	return func(handler middleware.Handler) middleware.Handler {
		return func(ctx context.Context, request any) (any, error) {
			if ctx == nil {
				return nil, apiError(fmt.Errorf("openfga authz: context is nil"))
			}
			serverTransport, ok := transport.FromServerContext(ctx)
			if !ok || serverTransport == nil {
				return nil, apiError(fmt.Errorf("openfga authz: server transport is missing"))
			}
			operation := serverTransport.Operation()
			rule := rules[operation]
			if rule == nil {
				return nil, apiError(fmt.Errorf("openfga authz: no authorization rule for operation %q", operation))
			}
			mode := rule.GetMode()
			switch mode {
			case authzpb.AuthzMode_AUTHZ_MODE_NONE:
				return handler(ctx, request)
			case authzpb.AuthzMode_AUTHZ_MODE_REQUIRED:
			default:
				return nil, apiError(fmt.Errorf("openfga authz: unsupported mode %s", mode))
			}

			actor, ok := security.ActorFrom(ctx)
			if !ok || actor.Type == security.ActorTypeAnonymous {
				return nil, apiError(fmt.Errorf("%w: authenticated actor is missing", ErrUnauthenticated))
			}
			resourceID, err := resolveTargetResourceID(rule, request)
			if err != nil {
				return nil, apiError(err)
			}
			allowed, err := authorizer.Check(ctx, actor, rule.GetAction(), rule.GetResourceType(), resourceID)
			if err != nil {
				return nil, apiError(err)
			}
			if !allowed {
				return nil, securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("permission denied")
			}
			return handler(ctx, request)
		}
	}
}

func resolveTargetResourceID(rule *authzpb.AuthzRule, request any) (string, error) {
	switch target := rule.GetTarget().(type) {
	case *authzpb.AuthzRule_ResourceId:
		if strings.TrimSpace(target.ResourceId) == "" || target.ResourceId != strings.TrimSpace(target.ResourceId) {
			return "", fmt.Errorf("openfga authz: authorization rule static resource_id is invalid")
		}
		return target.ResourceId, nil
	case *authzpb.AuthzRule_ResourceIdField:
		if strings.TrimSpace(target.ResourceIdField) == "" || target.ResourceIdField != strings.TrimSpace(target.ResourceIdField) {
			return "", fmt.Errorf("openfga authz: authorization rule resource_id_field is invalid")
		}
		resolved, err := resourceIDFromRequest(target.ResourceIdField, request)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
		return resolved, nil
	case *authzpb.AuthzRule_ResourceName:
		fieldPath, pattern, variable, err := resolveResourceNameRuleTarget(target.ResourceName)
		if err != nil {
			return "", err
		}
		resolved, err := resourceIDFromResourceName(fieldPath, pattern, variable, request)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
		return resolved, nil
	default:
		return "", fmt.Errorf("openfga authz: authorization rule target is missing")
	}
}

func resolveResourceNameRuleTarget(target *authzpb.ResourceNameTarget) (string, string, string, error) {
	if target == nil {
		return "", "", "", fmt.Errorf("openfga authz: authorization rule resource_name target is missing")
	}
	fieldPath := target.GetField()
	if strings.TrimSpace(fieldPath) == "" || fieldPath != strings.TrimSpace(fieldPath) {
		return "", "", "", fmt.Errorf("openfga authz: authorization rule resource_name.field is invalid")
	}
	pattern := target.GetPattern()
	if strings.TrimSpace(pattern) == "" || pattern != strings.TrimSpace(pattern) ||
		strings.HasPrefix(pattern, "/") || strings.HasSuffix(pattern, "/") {
		return "", "", "", fmt.Errorf("openfga authz: authorization rule resource_name.pattern is invalid")
	}
	if err := resourcename.ValidatePattern(pattern); err != nil {
		return "", "", "", fmt.Errorf("openfga authz: authorization rule resource_name.pattern %q: %w", pattern, err)
	}
	var variables []string
	var sc resourcename.Scanner
	sc.Init(pattern)
	for index := 0; sc.Scan(); index++ {
		seg := sc.Segment()
		if seg.IsVariable() != (index%2 == 1) {
			return "", "", "", fmt.Errorf("openfga authz: authorization rule resource_name.pattern %q has invalid segment order", pattern)
		}
		if seg.IsVariable() {
			v := string(seg.Literal())
			if slices.Contains(variables, v) {
				return "", "", "", fmt.Errorf("openfga authz: authorization rule resource_name.pattern %q repeats variable %q", pattern, v)
			}
			variables = append(variables, v)
		}
	}
	if len(variables) == 0 {
		return "", "", "", fmt.Errorf("openfga authz: authorization rule resource_name.pattern %q has no variables", pattern)
	}
	variable := target.GetVariable()
	if variable != strings.TrimSpace(variable) {
		return "", "", "", fmt.Errorf("openfga authz: authorization rule resource_name.variable is invalid")
	}
	if variable == "" {
		if len(variables) != 1 {
			return "", "", "", fmt.Errorf("openfga authz: authorization rule resource_name.variable is required for pattern %q", pattern)
		}
		variable = variables[0]
	} else if !slices.Contains(variables, variable) {
		return "", "", "", fmt.Errorf("openfga authz: authorization rule resource_name.variable %q not found in pattern %q", variable, pattern)
	}
	return fieldPath, pattern, variable, nil
}

func resolveRequestField(fieldPath string, request any) (protoreflect.FieldDescriptor, protoreflect.Value, error) {
	message, ok := request.(proto.Message)
	if !ok {
		return nil, protoreflect.Value{}, fmt.Errorf("openfga authz: request is not a proto message")
	}
	current := message.ProtoReflect()
	if !current.IsValid() {
		return nil, protoreflect.Value{}, fmt.Errorf("openfga authz: request proto message is invalid")
	}
	segments := strings.Split(fieldPath, ".")
	for index, segment := range segments {
		field := current.Descriptor().Fields().ByName(protoreflect.Name(segment))
		if field == nil {
			return nil, protoreflect.Value{}, fmt.Errorf("openfga authz: resource field %q is missing", strings.Join(segments[:index+1], "."))
		}
		if oneof := field.ContainingOneof(); oneof != nil && !oneof.IsSynthetic() {
			return nil, protoreflect.Value{}, fmt.Errorf("openfga authz: resource field %q belongs to a oneof", strings.Join(segments[:index+1], "."))
		}
		if index < len(segments)-1 {
			if (field.Kind() != protoreflect.MessageKind && field.Kind() != protoreflect.GroupKind) || field.IsList() || field.IsMap() || !current.Has(field) {
				return nil, protoreflect.Value{}, fmt.Errorf("openfga authz: resource field %q is unavailable", strings.Join(segments[:index+1], "."))
			}
			current = current.Get(field).Message()
			continue
		}
		if field.IsList() || field.IsMap() {
			return nil, protoreflect.Value{}, fmt.Errorf("openfga authz: resource field %q is not singular", fieldPath)
		}
		if field.HasPresence() && !current.Has(field) {
			return nil, protoreflect.Value{}, fmt.Errorf("openfga authz: resource field %q is unavailable", fieldPath)
		}
		return field, current.Get(field), nil
	}
	return nil, protoreflect.Value{}, fmt.Errorf("openfga authz: resource field path is empty")
}

func resourceIDFromRequest(fieldPath string, request any) (string, error) {
	field, value, err := resolveRequestField(fieldPath, request)
	if err != nil {
		return "", err
	}
	var resourceID string
	switch field.Kind() {
	case protoreflect.StringKind:
		resourceID = value.String()
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		resourceID = strconv.FormatInt(value.Int(), 10)
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		resourceID = strconv.FormatUint(value.Uint(), 10)
	default:
		return "", fmt.Errorf("openfga authz: resource field %q has unsupported kind %s", fieldPath, field.Kind())
	}
	if strings.TrimSpace(resourceID) == "" {
		return "", fmt.Errorf("openfga authz: resource field %q is empty", fieldPath)
	}
	return resourceID, nil
}

func resourceIDFromResourceName(fieldPath, pattern, variable string, request any) (string, error) {
	field, value, err := resolveRequestField(fieldPath, request)
	if err != nil {
		return "", err
	}
	if field.Kind() != protoreflect.StringKind {
		return "", fmt.Errorf("openfga authz: resource_name field %q has unsupported kind %s", fieldPath, field.Kind())
	}
	rawName := value.String()
	if rawName == "" || strings.HasPrefix(rawName, "/") || strings.HasSuffix(rawName, "/") || !resourcename.Match(pattern, rawName) {
		return "", fmt.Errorf("openfga authz: resource_name %q does not match pattern %q", rawName, pattern)
	}

	var patScanner, valScanner resourcename.Scanner
	patScanner.Init(pattern)
	valScanner.Init(rawName)
	var extracted string
	for patScanner.Scan() && valScanner.Scan() {
		valSeg := valScanner.Segment()
		if strings.TrimSpace(string(valSeg)) == "" {
			return "", fmt.Errorf("openfga authz: resource_name %q contains blank segment", rawName)
		}
		if patSeg := patScanner.Segment(); patSeg.IsVariable() && string(patSeg.Literal()) == variable {
			extracted = string(valSeg)
		}
	}
	if extracted == "" || extracted == resourcename.Wildcard {
		return "", fmt.Errorf("openfga authz: resource_name %q variable %q must not be wildcard %q", rawName, variable, resourcename.Wildcard)
	}
	return extracted, nil
}

func apiError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication required").WithCause(err)
	case errors.Is(err, ErrInvalidInput):
		return securityerrorspb.ErrorSecurityErrorReasonInvalidArgument("invalid authorization argument").WithCause(err)
	case errors.Is(err, ErrUnavailable):
		return securityerrorspb.ErrorSecurityErrorReasonUnavailable("authorization service unavailable").WithCause(err)
	}

	var rateLimit fgasdk.FgaApiRateLimitExceededError
	var providerInternal fgasdk.FgaApiInternalError
	if errors.As(err, &rateLimit) || errors.As(err, &providerInternal) {
		return securityerrorspb.ErrorSecurityErrorReasonUnavailable("authorization service unavailable").WithCause(err)
	}

	var required fgaclient.FgaRequiredParamError
	var invalid fgaclient.FgaInvalidError
	var validation fgasdk.FgaApiValidationError
	var unsupportedType *json.UnsupportedTypeError
	var unsupportedValue *json.UnsupportedValueError
	if errors.As(err, &required) || errors.As(err, &invalid) || errors.As(err, &validation) ||
		errors.As(err, &unsupportedType) || errors.As(err, &unsupportedValue) {
		return securityerrorspb.ErrorSecurityErrorReasonInvalidArgument("invalid authorization argument").WithCause(err)
	}

	if _, ok := errors.AsType[net.Error](err); ok {
		return securityerrorspb.ErrorSecurityErrorReasonUnavailable("authorization service unavailable").WithCause(err)
	}
	return securityerrorspb.ErrorSecurityErrorReasonInternal("internal authorization error").WithCause(err)
}

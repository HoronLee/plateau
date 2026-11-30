package main

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	mcppb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/mcp/v1"
	"github.com/Servora-Kit/plateau/internal/codegen/ruleplan"
	"google.golang.org/protobuf/compiler/protogen"
)

var toolNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func validateDeclaredRule(ctx ruleplan.DeclarationContext, rule *mcppb.ToolRule) error {
	if rule == nil {
		return nil
	}
	method := "<service_default>"
	if ctx.Method != nil {
		method = string(ctx.Method.Desc.Name())
	}
	file := ctx.File.Desc.Path()
	service := string(ctx.Service.Desc.FullName())

	switch mode := rule.GetMode(); mode {
	case mcppb.McpMode_MCP_MODE_UNSPECIFIED,
		mcppb.McpMode_MCP_MODE_DISABLED,
		mcppb.McpMode_MCP_MODE_ENABLED:
	default:
		return fmt.Errorf("%s: service %s method %s: unknown McpMode %d", file, service, method, mode)
	}

	switch safety := rule.GetSafety(); safety {
	case mcppb.ToolSafety_TOOL_SAFETY_UNSPECIFIED,
		mcppb.ToolSafety_TOOL_SAFETY_READ_ONLY,
		mcppb.ToolSafety_TOOL_SAFETY_NON_DESTRUCTIVE,
		mcppb.ToolSafety_TOOL_SAFETY_IDEMPOTENT,
		mcppb.ToolSafety_TOOL_SAFETY_DESTRUCTIVE:
	default:
		return fmt.Errorf("%s: service %s method %s: unknown ToolSafety %d", file, service, method, safety)
	}

	if ctx.Method == nil && rule.GetName() != "" {
		return fmt.Errorf("%s: service %s: service_default must not set tool name %q", file, service, rule.GetName())
	}
	if name := rule.GetName(); name != "" {
		if strings.TrimSpace(name) != name || !toolNamePattern.MatchString(name) {
			return fmt.Errorf("%s: service %s method %s: invalid tool name %q (must match %s)", file, service, method, name, toolNamePattern.String())
		}
	}
	if rule.GetMode() == mcppb.McpMode_MCP_MODE_UNSPECIFIED &&
		(rule.GetName() != "" || rule.GetDescription() != "" || rule.GetSafety() != mcppb.ToolSafety_TOOL_SAFETY_UNSPECIFIED) {
		return fmt.Errorf("%s: service %s method %s: rule setting name, description, or safety must explicitly set mode", file, service, method)
	}
	return nil
}

func acceptMergedRule(mc ruleplan.MethodContext, rule *mcppb.ToolRule, seenNames map[string]string) (bool, error) {
	switch rule.GetMode() {
	case mcppb.McpMode_MCP_MODE_DISABLED:
		return false, nil
	case mcppb.McpMode_MCP_MODE_ENABLED:
	default:
		return false, fmt.Errorf("%s: operation %s: merged rule must resolve to MCP_MODE_ENABLED or MCP_MODE_DISABLED", mc.File.Desc.Path(), mc.Operation)
	}

	if mc.Method.Desc.IsStreamingClient() || mc.Method.Desc.IsStreamingServer() {
		return false, fmt.Errorf("%s: operation %s: streaming RPCs cannot set MCP_MODE_ENABLED", mc.File.Desc.Path(), mc.Operation)
	}

	name := resolveToolName(mc.File, mc.Method, rule.GetName())
	if !toolNamePattern.MatchString(name) {
		return false, fmt.Errorf("%s: operation %s: resolved tool name %q exceeds 64 chars or contains invalid characters", mc.File.Desc.Path(), mc.Operation, name)
	}
	if prevOp, dup := seenNames[name]; dup && prevOp != mc.Operation {
		return false, fmt.Errorf("%s: operation %s: duplicate MCP tool name %q (already used by %s)", mc.File.Desc.Path(), mc.Operation, name, prevOp)
	}
	seenNames[name] = mc.Operation
	return true, nil
}

func resolveToolName(file *protogen.File, method *protogen.Method, explicit string) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return trimmed
	}
	prefix := appPrefix(string(file.Desc.Package()))
	methodSnake := toSnakeCase(string(method.Desc.Name()))
	if prefix == "" {
		return methodSnake
	}
	return prefix + "_" + methodSnake
}

func appPrefix(protoPkg string) string {
	parts := strings.Split(strings.TrimSpace(protoPkg), ".")
	if len(parts) == 0 || parts[0] == "" {
		return ""
	}
	if parts[0] == "plateau" && len(parts) >= 2 {
		return toSnakeCase(parts[1])
	}
	return toSnakeCase(parts[0])
}

func toSnakeCase(s string) string {
	normalized := strings.ReplaceAll(s, "OAuth", "Oauth")
	runes := []rune(normalized)
	var b strings.Builder
	b.Grow(len(runes) + 4)
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 {
				prev := runes[i-1]
				nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
				if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
					b.WriteByte('_')
				}
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

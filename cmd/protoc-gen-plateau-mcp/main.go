// Command protoc-gen-plateau-mcp generates Kratos-integrated MCP tool
// registration stubs (*_mcp.pb.go) from plateau.security.mcp.v1 annotations.
package main

import (
	mcppb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/mcp/v1"
	"github.com/Servora-Kit/plateau/internal/codegen/ruleplan"
	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/types/pluginpb"
)

func main() {
	protogen.Options{}.Run(func(gen *protogen.Plugin) error {
		gen.SupportedFeatures = uint64(pluginpb.CodeGeneratorResponse_FEATURE_PROTO3_OPTIONAL)
		return generate(gen)
	})
}

func generate(gen *protogen.Plugin) error {
	seenNames := make(map[string]string) // tool name -> operation
	groups, err := ruleplan.Build(gen, ruleplan.Config[*mcppb.ToolRule]{
		MethodExtension:  mcppb.E_Rule,
		ServiceExtension: mcppb.E_ServiceDefault,
		ValidateDeclared: validateDeclaredRule,
		AcceptMerged: func(mc ruleplan.MethodContext, rule *mcppb.ToolRule) (bool, error) {
			return acceptMergedRule(mc, rule, seenNames)
		},
	})
	if err != nil {
		return err
	}

	enabledByOp := make(map[string]*mcppb.ToolRule)
	for _, group := range groups {
		for _, entry := range group.Entries {
			enabledByOp[entry.Operation] = entry.Rule
		}
	}
	if len(enabledByOp) == 0 {
		return nil
	}

	resourcePatterns := collectResourcePatterns(gen.Files)
	for _, file := range gen.Files {
		if !file.Generate {
			continue
		}
		if err := generateFile(gen, file, enabledByOp, resourcePatterns); err != nil {
			return err
		}
	}
	return nil
}

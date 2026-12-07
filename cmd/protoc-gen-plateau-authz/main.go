// Command protoc-gen-plateau-authz translates Plateau AuthZ annotations into
// authz_rules.gen.go files consumed by Plateau AuthZ runtime.
package main

import (
	"fmt"
	"path"
	"strings"

	authzpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authz/v1"
	"github.com/HoronLee/plateau/internal/codegen/ruleplan"
	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/pluginpb"
)

func main() {
	protogen.Options{}.Run(func(gen *protogen.Plugin) error {
		gen.SupportedFeatures = uint64(pluginpb.CodeGeneratorResponse_FEATURE_PROTO3_OPTIONAL)
		return generate(gen)
	})
}

func generate(gen *protogen.Plugin) error {
	groups, err := ruleplan.Build(gen, ruleplan.Config[*authzpb.AuthzRule]{
		MethodExtension:  authzpb.E_Rule,
		ServiceExtension: authzpb.E_ServiceDefault,
		ValidateDeclared: validateDeclaredRule,
		AcceptMerged: func(context ruleplan.MethodContext, rule *authzpb.AuthzRule) (bool, error) {
			if err := validateCheckRule(context.Operation, rule, context.Method.Input.Desc); err != nil {
				return false, err
			}
			return true, nil
		},
	})
	if err != nil {
		return err
	}
	for _, group := range groups {
		file := group.TargetFile
		generated := gen.NewGeneratedFile(
			path.Join(group.Directory, "authz_rules.gen.go"),
			file.GoImportPath,
		)
		generateFile(generated, file.GoPackageName, group.Entries)
	}
	return nil
}

func validateDeclaredRule(context ruleplan.DeclarationContext, rule *authzpb.AuthzRule) error {
	if rule == nil {
		return nil
	}
	switch rule.GetMode() {
	case authzpb.AuthzMode_AUTHZ_MODE_UNSPECIFIED,
		authzpb.AuthzMode_AUTHZ_MODE_NONE,
		authzpb.AuthzMode_AUTHZ_MODE_REQUIRED:
		return nil
	default:
		method := "<service_default>"
		if context.Method != nil {
			method = string(context.Method.Desc.Name())
		}
		return fmt.Errorf(
			"authz: %s service %s method %s: unknown AuthzMode %d",
			context.File.Desc.Path(), context.Service.Desc.FullName(), method, rule.GetMode(),
		)
	}
}

func validateCheckRule(operation string, rule *authzpb.AuthzRule, input protoreflect.MessageDescriptor) error {
	if rule.GetMode() != authzpb.AuthzMode_AUTHZ_MODE_REQUIRED {
		return nil
	}
	action := rule.GetAction()
	if strings.TrimSpace(action) == "" {
		return fmt.Errorf("authz: operation %q REQUIRED rule requires action", operation)
	}
	if action != strings.TrimSpace(action) {
		return fmt.Errorf("authz: operation %q action must not contain leading or trailing whitespace", operation)
	}
	resourceType := rule.GetResourceType()
	if strings.TrimSpace(resourceType) == "" {
		return fmt.Errorf("authz: operation %q REQUIRED rule requires resource_type", operation)
	}
	if resourceType != strings.TrimSpace(resourceType) {
		return fmt.Errorf("authz: operation %q resource_type must not contain leading or trailing whitespace", operation)
	}
	resourceID := rule.GetResourceId()
	fieldPath := rule.GetResourceIdField()
	if (resourceID == "") == (fieldPath == "") {
		return fmt.Errorf("authz: operation %q REQUIRED rule requires exactly one non-empty resource target", operation)
	}
	if resourceID != "" {
		if resourceID != strings.TrimSpace(resourceID) {
			return fmt.Errorf("authz: operation %q resource_id must not contain leading or trailing whitespace", operation)
		}
		return nil
	}
	if fieldPath != strings.TrimSpace(fieldPath) {
		return fmt.Errorf("authz: operation %q resource_id_field must not contain leading or trailing whitespace", operation)
	}

	current := input
	segments := strings.Split(fieldPath, ".")
	for index, segment := range segments {
		if segment == "" {
			return fmt.Errorf("authz: operation %q resource_id_field %q contains an empty segment", operation, fieldPath)
		}
		field := current.Fields().ByName(protoreflect.Name(segment))
		if field == nil {
			return fmt.Errorf("authz: operation %q resource_id_field %q: field %q not found in %s", operation, fieldPath, segment, current.FullName())
		}
		if field.IsList() || field.IsMap() {
			return fmt.Errorf("authz: operation %q resource_id_field %q: field %q is repeated or map", operation, fieldPath, segment)
		}
		if oneof := field.ContainingOneof(); oneof != nil && !oneof.IsSynthetic() {
			return fmt.Errorf("authz: operation %q resource_id_field %q: field %q belongs to oneof %q", operation, fieldPath, segment, oneof.Name())
		}

		last := index == len(segments)-1
		if !last {
			if field.Kind() != protoreflect.MessageKind && field.Kind() != protoreflect.GroupKind {
				return fmt.Errorf("authz: operation %q resource_id_field %q: intermediate field %q is not a message", operation, fieldPath, segment)
			}
			current = field.Message()
			continue
		}
		if field.Kind() == protoreflect.MessageKind || field.Kind() == protoreflect.GroupKind || !validResourceIDKind(field.Kind()) {
			return fmt.Errorf("authz: operation %q resource_id_field %q has unsupported terminal kind %s", operation, fieldPath, field.Kind())
		}
	}
	return nil
}

func validResourceIDKind(kind protoreflect.Kind) bool {
	switch kind {
	case protoreflect.StringKind,
		protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind,
		protoreflect.Uint32Kind, protoreflect.Fixed32Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return true
	default:
		return false
	}
}

func generateFile(g *protogen.GeneratedFile, packageName protogen.GoPackageName, rules []ruleplan.Entry[*authzpb.AuthzRule]) {
	authzPackage := protogen.GoImportPath("github.com/HoronLee/plateau/api/gen/go/plateau/security/authz/v1")
	protoPackage := protogen.GoImportPath("google.golang.org/protobuf/proto")

	g.P("// Code generated by protoc-gen-plateau-authz. DO NOT EDIT.")
	g.P()
	g.P("package ", packageName)
	g.P()

	authzRule := g.QualifiedGoIdent(protogen.GoIdent{GoName: "AuthzRule", GoImportPath: authzPackage})
	protoClone := g.QualifiedGoIdent(protogen.GoIdent{GoName: "Clone", GoImportPath: protoPackage})
	resourceID := g.QualifiedGoIdent(protogen.GoIdent{GoName: "AuthzRule_ResourceId", GoImportPath: authzPackage})
	resourceIDField := g.QualifiedGoIdent(protogen.GoIdent{GoName: "AuthzRule_ResourceIdField", GoImportPath: authzPackage})

	g.P("// _authzRules is the immutable backing store for AuthzRules.")
	g.P("var _authzRules = map[string]*", authzRule, "{")
	for _, entry := range rules {
		rule := entry.Rule
		modeIdent := g.QualifiedGoIdent(protogen.GoIdent{
			GoName:       "AuthzMode_" + rule.GetMode().String(),
			GoImportPath: authzPackage,
		})
		g.P(fmt.Sprintf("\t%q: {", entry.Operation))
		g.P("\t\tMode: ", modeIdent, ",")
		if rule.GetAction() != "" {
			g.P(fmt.Sprintf("\t\tAction: %q,", rule.GetAction()))
		}
		if rule.GetResourceType() != "" {
			g.P(fmt.Sprintf("\t\tResourceType: %q,", rule.GetResourceType()))
		}
		if rule.GetResourceId() != "" {
			g.P(fmt.Sprintf("\t\tTarget: &%s{ResourceId: %q},", resourceID, rule.GetResourceId()))
		}
		if rule.GetResourceIdField() != "" {
			g.P(fmt.Sprintf("\t\tTarget: &%s{ResourceIdField: %q},", resourceIDField, rule.GetResourceIdField()))
		}
		g.P("\t},")
	}
	g.P("}")
	g.P()
	g.P("// AuthzRules returns a copy of the authorization rules for this package.")
	g.P("// Each call returns a fresh map and cloned rule messages.")
	g.P("func AuthzRules() map[string]*", authzRule, " {")
	g.P("\tm := make(map[string]*", authzRule, ", len(_authzRules))")
	g.P("\tfor k, v := range _authzRules {")
	g.P("\t\tm[k] = ", protoClone, "(v).(*", authzRule, ")")
	g.P("\t}")
	g.P("\treturn m")
	g.P("}")
}

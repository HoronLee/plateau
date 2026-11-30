package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

type schemaBuilder struct {
	rootFullName     protoreflect.FullName
	isUpdateRequest  bool
	resourcePatterns map[string][]string
	inProgress       map[protoreflect.FullName]bool
	needsDef         map[protoreflect.FullName]bool
	defs             map[string]map[string]any
}

func collectResourcePatterns(files []*protogen.File) map[string][]string {
	patterns := make(map[string][]string)
	for _, f := range files {
		collectMessageResourcePatterns(f.Messages, patterns)
	}
	return patterns
}

func collectMessageResourcePatterns(msgs []*protogen.Message, out map[string][]string) {
	for _, msg := range msgs {
		if res := resourceDescriptor(msg); res != nil && res.GetType() != "" && len(res.GetPattern()) > 0 {
			out[res.GetType()] = slices.Clone(res.GetPattern())
		}
		if len(msg.Messages) > 0 {
			collectMessageResourcePatterns(msg.Messages, out)
		}
	}
}

func buildInputSchemaJSON(root *protogen.Message, resourcePatterns map[string][]string) (string, error) {
	if root.Desc.FullName() == "google.protobuf.Empty" {
		return `{"additionalProperties":false,"type":"object"}`, nil
	}
	b := &schemaBuilder{
		rootFullName:     root.Desc.FullName(),
		isUpdateRequest:  isAIPUpdateRequest(root),
		resourcePatterns: resourcePatterns,
		inProgress:       make(map[protoreflect.FullName]bool),
		needsDef:         make(map[protoreflect.FullName]bool),
		defs:             make(map[string]map[string]any),
	}
	schema := b.messageSchema(root, true, false)
	if len(b.defs) > 0 {
		schema["$defs"] = b.defs
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func isAIPUpdateRequest(root *protogen.Message) bool {
	var hasFieldMask, hasResourceField bool
	for _, f := range root.Fields {
		if f.Desc.Kind() != protoreflect.MessageKind || f.Desc.IsList() || f.Desc.IsMap() {
			continue
		}
		if f.Message.Desc.FullName() == "google.protobuf.FieldMask" {
			hasFieldMask = true
		} else if resourceDescriptor(f.Message) != nil {
			hasResourceField = true
		}
	}
	return hasFieldMask && hasResourceField
}

func (b *schemaBuilder) messageSchema(msg *protogen.Message, isRoot, inUpdateResource bool) map[string]any {
	fullName := msg.Desc.FullName()
	if wkt, ok := wellKnownMessageSchema(fullName); ok {
		if isRoot && wkt["type"] != "object" {
			return map[string]any{"type": "object", "additionalProperties": false}
		}
		return wkt
	}

	defKey := string(fullName)
	if !isRoot {
		if _, exists := b.defs[defKey]; exists {
			return map[string]any{"$ref": "#/$defs/" + defKey}
		}
	}
	if b.inProgress[fullName] {
		b.needsDef[fullName] = true
		return map[string]any{"$ref": "#/$defs/" + defKey}
	}

	resDesc := resourceDescriptor(msg)
	isResourceMsg := resDesc != nil
	nestedInUpdateResource := inUpdateResource || (!isRoot && b.isUpdateRequest && isResourceMsg)

	b.inProgress[fullName] = true
	properties := make(map[string]any)
	var required []string

	for _, field := range msg.Fields {
		isOutputOnly, isRequired, isIdentifier := inspectFieldBehavior(field)
		isUpdateEtag := nestedInUpdateResource && isResourceMsg && field.Desc.Name() == "etag" && field.Desc.Kind() == protoreflect.StringKind

		if isOutputOnly && !isUpdateEtag {
			continue
		}
		if !isRoot && isResourceMsg && isIdentifier && !b.isUpdateRequest {
			continue
		}

		propName := field.Desc.JSONName()
		propSchema := b.fieldSchema(field, nestedInUpdateResource)

		if isResourceMsg && isIdentifier && len(resDesc.GetPattern()) > 0 {
			appendSchemaDescription(propSchema, formatResourcePatterns(resDesc.GetPattern()))
		}
		if isUpdateEtag {
			appendSchemaDescription(propSchema, "Resource etag for optimistic concurrency control")
		}
		if refPatterns := b.fieldResourceReferencePatterns(field); len(refPatterns) > 0 {
			appendSchemaDescription(propSchema, formatResourcePatterns(refPatterns))
		}
		applyValidateRules(field, propSchema)

		if desc := cleanComment(string(field.Comments.Leading)); desc != "" {
			prependSchemaDescription(propSchema, desc)
		}

		properties[propName] = propSchema
		switch {
		case nestedInUpdateResource:
			if isResourceMsg && isIdentifier {
				required = append(required, propName)
			}
		case isRequired:
			required = append(required, propName)
		}
	}
	delete(b.inProgress, fullName)

	obj := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
	}
	if len(properties) > 0 {
		obj["properties"] = properties
	}
	if len(required) > 0 {
		obj["required"] = required
	}

	if b.needsDef[fullName] {
		if isRoot {
			b.defs[defKey] = maps.Clone(obj)
			return obj
		}
		b.defs[defKey] = obj
		return map[string]any{"$ref": "#/$defs/" + defKey}
	}
	return obj
}

func (b *schemaBuilder) fieldSchema(field *protogen.Field, inUpdateResource bool) map[string]any {
	if field.Desc.IsMap() {
		valField := field.Message.Fields[1]
		return map[string]any{
			"type":                 "object",
			"additionalProperties": b.singularSchema(valField, inUpdateResource),
		}
	}
	elem := b.singularSchema(field, inUpdateResource)
	if field.Desc.IsList() {
		return map[string]any{
			"type":  "array",
			"items": elem,
		}
	}
	return elem
}

func (b *schemaBuilder) singularSchema(field *protogen.Field, inUpdateResource bool) map[string]any {
	switch field.Desc.Kind() {
	case protoreflect.BoolKind:
		return map[string]any{"type": "boolean"}
	case protoreflect.StringKind:
		return map[string]any{"type": "string"}
	case protoreflect.BytesKind:
		return map[string]any{"type": "string", "contentEncoding": "base64"}
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return map[string]any{"type": "integer"}
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return map[string]any{"type": []string{"string", "integer"}}
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return map[string]any{"type": "number"}
	case protoreflect.EnumKind:
		if field.Enum.Desc.FullName() == "google.protobuf.NullValue" {
			return map[string]any{"type": "null"}
		}
		values := make([]string, 0, len(field.Enum.Values))
		for _, v := range field.Enum.Values {
			values = append(values, string(v.Desc.Name()))
		}
		return map[string]any{
			"type": "string",
			"enum": values,
		}
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return b.messageSchema(field.Message, false, inUpdateResource)
	default:
		return map[string]any{"type": "string"}
	}
}

func wellKnownMessageSchema(fullName protoreflect.FullName) (map[string]any, bool) {
	switch fullName {
	case "google.protobuf.Empty":
		return map[string]any{"type": "object", "additionalProperties": false}, true
	case "google.protobuf.Timestamp":
		return map[string]any{
			"type":        "string",
			"format":      "date-time",
			"description": "RFC 3339 timestamp string",
		}, true
	case "google.protobuf.Duration":
		return map[string]any{
			"type":        "string",
			"description": "Duration string ending in 's' (e.g. 30s)",
		}, true
	case "google.protobuf.FieldMask":
		return map[string]any{
			"type":        "string",
			"description": "Comma-separated lowerCamelCase JSON field paths (e.g. displayName,profile.givenName)",
		}, true
	case "google.protobuf.Struct":
		return map[string]any{"type": "object"}, true
	case "google.protobuf.Value":
		return map[string]any{}, true
	case "google.protobuf.ListValue":
		return map[string]any{"type": "array"}, true
	case "google.protobuf.BoolValue":
		return map[string]any{"type": "boolean"}, true
	case "google.protobuf.StringValue":
		return map[string]any{"type": "string"}, true
	case "google.protobuf.BytesValue":
		return map[string]any{"type": "string", "contentEncoding": "base64"}, true
	case "google.protobuf.Int32Value", "google.protobuf.UInt32Value":
		return map[string]any{"type": "integer"}, true
	case "google.protobuf.Int64Value", "google.protobuf.UInt64Value":
		return map[string]any{"type": []string{"string", "integer"}}, true
	case "google.protobuf.FloatValue", "google.protobuf.DoubleValue":
		return map[string]any{"type": "number"}, true
	default:
		return nil, false
	}
}

func resourceDescriptor(msg *protogen.Message) *annotations.ResourceDescriptor {
	opts := msg.Desc.Options()
	if opts == nil || !proto.HasExtension(opts, annotations.E_Resource) {
		return nil
	}
	res, _ := proto.GetExtension(opts, annotations.E_Resource).(*annotations.ResourceDescriptor)
	return res
}

func (b *schemaBuilder) fieldResourceReferencePatterns(field *protogen.Field) []string {
	if field.Desc.Kind() != protoreflect.StringKind || field.Desc.IsMap() {
		return nil
	}
	opts := field.Desc.Options()
	if opts == nil || !proto.HasExtension(opts, annotations.E_ResourceReference) {
		return nil
	}
	ref, _ := proto.GetExtension(opts, annotations.E_ResourceReference).(*annotations.ResourceReference)
	if ref == nil {
		return nil
	}
	refType := ref.GetType()
	if refType == "" {
		refType = ref.GetChildType()
	}
	if refType == "" {
		return nil
	}
	return b.resourcePatterns[refType]
}

func formatResourcePatterns(patterns []string) string {
	if len(patterns) == 1 {
		return fmt.Sprintf("Resource name matching %q", patterns[0])
	}
	quoted := make([]string, 0, len(patterns))
	for _, p := range patterns {
		quoted = append(quoted, fmt.Sprintf("%q", p))
	}
	return "Resource name matching one of: " + strings.Join(quoted, ", ")
}

func applyValidateRules(field *protogen.Field, schema map[string]any) {
	opts := field.Desc.Options()
	if opts == nil || !proto.HasExtension(opts, validate.E_Field) {
		return
	}
	rules, _ := proto.GetExtension(opts, validate.E_Field).(*validate.FieldRules)
	if rules == nil || rules.GetIgnore() == validate.Ignore_IGNORE_ALWAYS {
		return
	}
	ignoreZero := rules.GetIgnore() == validate.Ignore_IGNORE_IF_ZERO_VALUE

	if sr := rules.GetString(); sr != nil && !field.Desc.IsList() && !field.Desc.IsMap() {
		if sr.HasMaxLen() {
			schema["maxLength"] = sr.GetMaxLen()
		}
		if sr.HasLen() && !ignoreZero {
			schema["minLength"] = sr.GetLen()
			schema["maxLength"] = sr.GetLen()
		} else if sr.HasMinLen() && !ignoreZero {
			schema["minLength"] = sr.GetMinLen()
		}
		if sr.HasPattern() {
			if !ignoreZero {
				schema["pattern"] = sr.GetPattern()
			} else {
				appendSchemaDescription(schema, fmt.Sprintf("When non-empty, must match %s", sr.GetPattern()))
			}
		}
	}
	if rr := rules.GetRepeated(); rr != nil && field.Desc.IsList() {
		if rr.HasMinItems() && !ignoreZero {
			schema["minItems"] = rr.GetMinItems()
		}
		if rr.HasMaxItems() {
			schema["maxItems"] = rr.GetMaxItems()
		}
	}
}

func appendSchemaDescription(schema map[string]any, hint string) {
	if hint == "" {
		return
	}
	existing, _ := schema["description"].(string)
	if existing == "" {
		schema["description"] = hint
		return
	}
	if !strings.Contains(existing, hint) {
		schema["description"] = existing + "; " + hint
	}
}

func prependSchemaDescription(schema map[string]any, leading string) {
	existing, _ := schema["description"].(string)
	if existing == "" {
		schema["description"] = leading
		return
	}
	if strings.Contains(leading, existing) {
		schema["description"] = leading
		return
	}
	schema["description"] = leading + " (" + existing + ")"
}

func inspectFieldBehavior(field *protogen.Field) (outputOnly, required, identifier bool) {
	opts := field.Desc.Options()
	if opts == nil || !proto.HasExtension(opts, annotations.E_FieldBehavior) {
		return false, false, false
	}
	behaviors, ok := proto.GetExtension(opts, annotations.E_FieldBehavior).([]annotations.FieldBehavior)
	if !ok {
		return false, false, false
	}
	for _, fb := range behaviors {
		switch fb {
		case annotations.FieldBehavior_OUTPUT_ONLY:
			outputOnly = true
		case annotations.FieldBehavior_REQUIRED:
			required = true
		case annotations.FieldBehavior_IDENTIFIER:
			identifier = true
		}
	}
	return outputOnly, required, identifier
}

func cleanComment(raw string) string {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	return strings.Join(cleaned, " ")
}

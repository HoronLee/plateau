package main

import (
	"encoding/json"
	"strings"
	"testing"

	"buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	mcppb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/mcp/v1"
	"github.com/Servora-Kit/plateau/internal/codegen/plugintest"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/pluginpb"
)

type methodSpec struct {
	name            string
	input           string
	output          string
	httpGet         string
	httpPost        string
	serverStreaming bool
	rule            *mcppb.ToolRule
}

type serviceSpec struct {
	name           string
	serviceDefault *mcppb.ToolRule
	methods        []methodSpec
}

type fileSpec struct {
	name     string
	protoPkg string
	goPkg    string
	generate bool
	messages []*descriptorpb.DescriptorProto
	enums    []*descriptorpb.EnumDescriptorProto
	services []serviceSpec
}

func runPluginScenario(t *testing.T, files []fileSpec) (*protogen.Plugin, error) {
	t.Helper()
	req := &pluginpb.CodeGeneratorRequest{
		ProtoFile: plugintest.DescriptorClosure(
			mcppb.File_plateau_security_mcp_v1_annotations_proto,
			annotations.File_google_api_annotations_proto,
			annotations.File_google_api_field_behavior_proto,
			annotations.File_google_api_resource_proto,
			validate.File_buf_validate_validate_proto,
			emptypb.File_google_protobuf_empty_proto,
			timestamppb.File_google_protobuf_timestamp_proto,
			fieldmaskpb.File_google_protobuf_field_mask_proto,
		),
		Parameter: new("paths=source_relative"),
	}
	for _, f := range files {
		req.ProtoFile = append(req.ProtoFile, buildFileDescriptor(f))
		if f.generate {
			req.FileToGenerate = append(req.FileToGenerate, f.name)
		}
	}
	plugin, err := protogen.Options{}.New(req)
	if err != nil {
		t.Fatalf("protogen.Options.New: %v", err)
	}
	return plugin, generate(plugin)
}

func buildFileDescriptor(f fileSpec) *descriptorpb.FileDescriptorProto {
	fd := &descriptorpb.FileDescriptorProto{
		Name:    new(f.name),
		Package: new(f.protoPkg),
		Syntax:  new(protoreflect.Proto3.String()),
		Dependency: []string{
			"google/protobuf/descriptor.proto",
			"google/protobuf/empty.proto",
			"google/protobuf/timestamp.proto",
			"google/protobuf/field_mask.proto",
			"google/api/annotations.proto",
			"google/api/field_behavior.proto",
			"google/api/resource.proto",
			"buf/validate/validate.proto",
			"plateau/security/mcp/v1/annotations.proto",
		},
		Options:     &descriptorpb.FileOptions{GoPackage: new(f.goPkg)},
		MessageType: f.messages,
		EnumType:    f.enums,
	}
	for _, svc := range f.services {
		sd := &descriptorpb.ServiceDescriptorProto{Name: new(svc.name)}
		if svc.serviceDefault != nil {
			opts := &descriptorpb.ServiceOptions{}
			proto.SetExtension(opts, mcppb.E_ServiceDefault, svc.serviceDefault)
			sd.Options = opts
		}
		for _, m := range svc.methods {
			inType := m.input
			if inType == "" {
				inType = ".google.protobuf.Empty"
			}
			outType := m.output
			if outType == "" {
				outType = ".google.protobuf.Empty"
			}
			md := &descriptorpb.MethodDescriptorProto{
				Name:            new(m.name),
				InputType:       new(inType),
				OutputType:      new(outType),
				ServerStreaming: new(m.serverStreaming),
			}
			var opts *descriptorpb.MethodOptions
			if m.rule != nil {
				opts = &descriptorpb.MethodOptions{}
				proto.SetExtension(opts, mcppb.E_Rule, m.rule)
			}
			if m.httpGet != "" || m.httpPost != "" {
				if opts == nil {
					opts = &descriptorpb.MethodOptions{}
				}
				var httpRule *annotations.HttpRule
				if m.httpGet != "" {
					httpRule = &annotations.HttpRule{Pattern: &annotations.HttpRule_Get{Get: m.httpGet}}
				} else {
					httpRule = &annotations.HttpRule{Pattern: &annotations.HttpRule_Post{Post: m.httpPost}}
				}
				proto.SetExtension(opts, annotations.E_Http, httpRule)
			}
			md.Options = opts
			sd.Method = append(sd.Method, md)
		}
		fd.Service = append(fd.Service, sd)
	}
	return fd
}

func fieldWithBehavior(name, jsonName string, num int32, typ descriptorpb.FieldDescriptorProto_Type, typeName string, behaviors ...annotations.FieldBehavior) *descriptorpb.FieldDescriptorProto {
	fd := &descriptorpb.FieldDescriptorProto{
		Name:     new(name),
		JsonName: new(jsonName),
		Number:   new(num),
		Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:     typ.Enum(),
	}
	if typeName != "" {
		fd.TypeName = new(typeName)
	}
	if len(behaviors) > 0 {
		opts := &descriptorpb.FieldOptions{}
		proto.SetExtension(opts, annotations.E_FieldBehavior, behaviors)
		fd.Options = opts
	}
	return fd
}

func TestGenerateStubSchemaSafetyAndCompiles(t *testing.T) {
	t.Parallel()

	recursiveNode := &descriptorpb.DescriptorProto{
		Name: new("FilterNode"),
		Field: []*descriptorpb.FieldDescriptorProto{
			fieldWithBehavior("email", "email", 1, descriptorpb.FieldDescriptorProto_TYPE_STRING, "", annotations.FieldBehavior_REQUIRED),
			fieldWithBehavior("created_at", "createdAt", 2, descriptorpb.FieldDescriptorProto_TYPE_MESSAGE, ".google.protobuf.Timestamp"),
			fieldWithBehavior("update_mask", "updateMask", 3, descriptorpb.FieldDescriptorProto_TYPE_MESSAGE, ".google.protobuf.FieldMask"),
			fieldWithBehavior("status", "status", 4, descriptorpb.FieldDescriptorProto_TYPE_ENUM, ".plateau.admin.demo.v1.UserStatus"),
			fieldWithBehavior("page_size", "pageSize", 5, descriptorpb.FieldDescriptorProto_TYPE_INT64, ""),
			fieldWithBehavior("secret_hash", "secretHash", 6, descriptorpb.FieldDescriptorProto_TYPE_STRING, "", annotations.FieldBehavior_OUTPUT_ONLY),
			{
				Name:     new("children"),
				JsonName: new("children"),
				Number:   new(int32(7)),
				Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
				Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
				TypeName: new(".plateau.admin.demo.v1.FilterNode"),
			},
		},
	}

	statusEnum := &descriptorpb.EnumDescriptorProto{
		Name: new("UserStatus"),
		Value: []*descriptorpb.EnumValueDescriptorProto{
			{Name: new("USER_STATUS_UNSPECIFIED"), Number: new(int32(0))},
			{Name: new("USER_STATUS_ACTIVE"), Number: new(int32(1))},
		},
	}

	files := []fileSpec{{
		name:     "plateau/admin/demo/v1/demo.proto",
		protoPkg: "plateau.admin.demo.v1",
		goPkg:    "example.com/gen/plateau/admin/demo/v1;demov1",
		generate: true,
		messages: []*descriptorpb.DescriptorProto{recursiveNode},
		enums:    []*descriptorpb.EnumDescriptorProto{statusEnum},
		services: []serviceSpec{{
			name:           "DemoService",
			serviceDefault: &mcppb.ToolRule{Mode: mcppb.McpMode_MCP_MODE_ENABLED},
			methods: []methodSpec{
				{
					name:    "GetOAuthClient",
					httpGet: "/v1/admin/clients/{id}",
					input:   ".plateau.security.mcp.v1.ToolRule",
					output:  ".plateau.security.mcp.v1.ToolRule",
				},
				{
					name:     "CreateOAuthClient",
					httpPost: "/v1/admin/clients",
					input:    ".plateau.admin.demo.v1.FilterNode",
					output:   ".google.protobuf.Empty",
				},
				{
					name:     "DeleteUser",
					httpPost: "/v1/admin/users/{id}:delete",
					rule: &mcppb.ToolRule{
						Mode:   mcppb.McpMode_MCP_MODE_ENABLED,
						Safety: mcppb.ToolSafety_TOOL_SAFETY_DESTRUCTIVE,
					},
				},
				{
					name: "HiddenSessionCheck",
					rule: &mcppb.ToolRule{Mode: mcppb.McpMode_MCP_MODE_DISABLED},
				},
			},
		}},
	}}

	plugin, err := runPluginScenario(t, files)
	if err != nil {
		t.Fatalf("runPluginScenario() error = %v", err)
	}
	src := plugintest.OnlyGeneratedFile(t, plugintest.ResponseFiles(plugin), "demo_mcp.pb.go")

	for _, want := range []string{
		`"admin_get_oauth_client"`,
		`ToolSafety_TOOL_SAFETY_READ_ONLY`,
		`"admin_create_oauth_client"`,
		`ToolSafety_TOOL_SAFETY_NON_DESTRUCTIVE`,
		`"admin_delete_user"`,
		`ToolSafety_TOOL_SAFETY_DESTRUCTIVE`,
		`\"required\":[\"email\"]`,
		`\"$defs\"`,
		`\"USER_STATUS_ACTIVE\"`,
	} {
		if !strings.Contains(src, want) {
			t.Fatalf("generated source missing %q\n--- source ---\n%s", want, src)
		}
	}
	if strings.Contains(src, "secretHash") || strings.Contains(src, "HiddenSessionCheck") {
		t.Fatalf("generated source leaked OUTPUT_ONLY field or DISABLED method:\n%s", src)
	}

	// Verify generated code compiles cleanly with go vet/test against transport/server/mcp.
	compileFiles := []fileSpec{{
		name:     "plateau/admin/ping/v1/ping.proto",
		protoPkg: "plateau.admin.ping.v1",
		goPkg:    "example.com/gen/plateau/admin/ping/v1;pingv1",
		generate: true,
		services: []serviceSpec{{
			name:           "PingService",
			serviceDefault: &mcppb.ToolRule{Mode: mcppb.McpMode_MCP_MODE_ENABLED},
			methods: []methodSpec{{
				name:    "Ping",
				httpGet: "/v1/admin/ping",
				input:   ".google.protobuf.Empty",
				output:  ".google.protobuf.Empty",
			}},
		}},
	}}
	compilePlugin, err := runPluginScenario(t, compileFiles)
	if err != nil {
		t.Fatalf("compile scenario error = %v", err)
	}
	compileSrc := plugintest.OnlyGeneratedFile(t, plugintest.ResponseFiles(compilePlugin), "ping_mcp.pb.go")
	plugintest.AssertGeneratedGoCompiles(t, compileSrc, "pingv1")

	// Also ensure every InputSchema literal in demo_mcp.pb.go is valid JSON object.
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "InputSchema: json.RawMessage(") {
			continue
		}
		quoted := strings.TrimPrefix(line, "InputSchema: json.RawMessage(")
		quoted = strings.TrimSuffix(quoted, "),")
		var rawStr string
		if err := json.Unmarshal([]byte(quoted), &rawStr); err != nil {
			t.Fatalf("unquote InputSchema literal %s: %v", quoted, err)
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(rawStr), &obj); err != nil || obj["type"] != "object" {
			t.Fatalf("invalid InputSchema JSON %s: %v", rawStr, err)
		}
	}
}

func TestGenerateRejectsInvalidDeclarations(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		service serviceSpec
		wantErr string
	}{
		{
			name: "streaming enabled rejected",
			service: serviceSpec{
				name:           "StreamSvc",
				serviceDefault: &mcppb.ToolRule{Mode: mcppb.McpMode_MCP_MODE_ENABLED},
				methods:        []methodSpec{{name: "Watch", serverStreaming: true}},
			},
			wantErr: "streaming RPCs cannot set MCP_MODE_ENABLED",
		},
		{
			name: "safety without explicit mode rejected",
			service: serviceSpec{
				name:           "OverrideSvc",
				serviceDefault: &mcppb.ToolRule{Mode: mcppb.McpMode_MCP_MODE_ENABLED},
				methods: []methodSpec{{
					name: "DropAll",
					rule: &mcppb.ToolRule{Safety: mcppb.ToolSafety_TOOL_SAFETY_DESTRUCTIVE},
				}},
			},
			wantErr: "must explicitly set mode",
		},
		{
			name: "duplicate tool name rejected",
			service: serviceSpec{
				name: "DupSvc",
				methods: []methodSpec{
					{name: "One", rule: &mcppb.ToolRule{Mode: mcppb.McpMode_MCP_MODE_ENABLED, Name: "dup_tool"}},
					{name: "Two", rule: &mcppb.ToolRule{Mode: mcppb.McpMode_MCP_MODE_ENABLED, Name: "dup_tool"}},
				},
			},
			wantErr: "duplicate MCP tool name",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runPluginScenario(t, []fileSpec{{
				name:     "plateau/admin/bad/v1/bad.proto",
				protoPkg: "plateau.admin.bad.v1",
				goPkg:    "example.com/gen/bad;badv1",
				generate: true,
				services: []serviceSpec{tc.service},
			}})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestSchemaResourceCreateVsUpdateAndAnnotations(t *testing.T) {
	t.Parallel()

	userMsgOpts := &descriptorpb.MessageOptions{}
	proto.SetExtension(userMsgOpts, annotations.E_Resource, &annotations.ResourceDescriptor{
		Type:    "identity.plateau.dev/User",
		Pattern: []string{"users/{user}"},
	})
	userMsg := &descriptorpb.DescriptorProto{
		Name:    new("User"),
		Options: userMsgOpts,
		Field: []*descriptorpb.FieldDescriptorProto{
			fieldWithBehavior("name", "name", 1, descriptorpb.FieldDescriptorProto_TYPE_STRING, "", annotations.FieldBehavior_IDENTIFIER),
			fieldWithBehavior("email", "email", 2, descriptorpb.FieldDescriptorProto_TYPE_STRING, "", annotations.FieldBehavior_REQUIRED, annotations.FieldBehavior_IMMUTABLE),
			fieldWithBehavior("nickname", "nickname", 3, descriptorpb.FieldDescriptorProto_TYPE_STRING, "", annotations.FieldBehavior_OPTIONAL),
			fieldWithBehavior("etag", "etag", 4, descriptorpb.FieldDescriptorProto_TYPE_STRING, "", annotations.FieldBehavior_OUTPUT_ONLY),
			fieldWithBehavior("user_id", "userId", 5, descriptorpb.FieldDescriptorProto_TYPE_STRING, "", annotations.FieldBehavior_OUTPUT_ONLY),
		},
	}

	userIDField := fieldWithBehavior("user_id", "userId", 1, descriptorpb.FieldDescriptorProto_TYPE_STRING, "", annotations.FieldBehavior_OPTIONAL)
	if userIDField.Options == nil {
		userIDField.Options = &descriptorpb.FieldOptions{}
	}
	proto.SetExtension(userIDField.Options, validate.E_Field, &validate.FieldRules{
		Ignore: validate.Ignore_IGNORE_IF_ZERO_VALUE.Enum(),
		Type: &validate.FieldRules_String_{
			String_: &validate.StringRules{Pattern: new("^[a-z0-9-]+$")},
		},
	})

	pwdField := fieldWithBehavior("password", "password", 3, descriptorpb.FieldDescriptorProto_TYPE_STRING, "", annotations.FieldBehavior_REQUIRED)
	proto.SetExtension(pwdField.Options, validate.E_Field, &validate.FieldRules{
		Type: &validate.FieldRules_String_{
			String_: &validate.StringRules{MinLen: new(uint64(8)), MaxLen: new(uint64(128))},
		},
	})

	createReq := &descriptorpb.DescriptorProto{
		Name: new("CreateUserRequest"),
		Field: []*descriptorpb.FieldDescriptorProto{
			userIDField,
			fieldWithBehavior("user", "user", 2, descriptorpb.FieldDescriptorProto_TYPE_MESSAGE, ".plateau.admin.res.v1.User", annotations.FieldBehavior_REQUIRED),
			pwdField,
		},
	}

	updateReq := &descriptorpb.DescriptorProto{
		Name: new("UpdateUserRequest"),
		Field: []*descriptorpb.FieldDescriptorProto{
			fieldWithBehavior("user", "user", 1, descriptorpb.FieldDescriptorProto_TYPE_MESSAGE, ".plateau.admin.res.v1.User", annotations.FieldBehavior_REQUIRED),
			fieldWithBehavior("update_mask", "updateMask", 2, descriptorpb.FieldDescriptorProto_TYPE_MESSAGE, ".google.protobuf.FieldMask", annotations.FieldBehavior_REQUIRED),
		},
	}

	getNameField := fieldWithBehavior("name", "name", 1, descriptorpb.FieldDescriptorProto_TYPE_STRING, "", annotations.FieldBehavior_REQUIRED)
	proto.SetExtension(getNameField.Options, annotations.E_ResourceReference, &annotations.ResourceReference{
		Type: "identity.plateau.dev/User",
	})
	getReq := &descriptorpb.DescriptorProto{
		Name:  new("GetUserRequest"),
		Field: []*descriptorpb.FieldDescriptorProto{getNameField},
	}

	plugin, err := runPluginScenario(t, []fileSpec{{
		name:     "plateau/admin/res/v1/res.proto",
		protoPkg: "plateau.admin.res.v1",
		goPkg:    "example.com/gen/res;resv1",
		generate: true,
		messages: []*descriptorpb.DescriptorProto{userMsg, createReq, updateReq, getReq},
		services: []serviceSpec{{
			name:           "UserService",
			serviceDefault: &mcppb.ToolRule{Mode: mcppb.McpMode_MCP_MODE_ENABLED},
			methods: []methodSpec{
				{name: "CreateUser", httpPost: "/v1/users", input: ".plateau.admin.res.v1.CreateUserRequest"},
				{name: "UpdateUser", httpPost: "/v1/users/patch", input: ".plateau.admin.res.v1.UpdateUserRequest"},
				{name: "GetUser", httpGet: "/v1/users/{name}", input: ".plateau.admin.res.v1.GetUserRequest"},
			},
		}},
	}})
	if err != nil {
		t.Fatalf("runPluginScenario() error = %v", err)
	}
	src := plugintest.OnlyGeneratedFile(t, plugintest.ResponseFiles(plugin), "res_mcp.pb.go")

	schemas := extractGeneratedSchemas(t, src)
	createUserProp := schemas["admin_create_user"]["properties"].(map[string]any)["user"].(map[string]any)
	createProps := createUserProp["properties"].(map[string]any)
	if _, hasName := createProps["name"]; hasName {
		t.Fatalf("CreateUser user schema must omit IDENTIFIER name: %v", createProps)
	}
	if _, hasEtag := createProps["etag"]; hasEtag {
		t.Fatalf("CreateUser user schema must omit OUTPUT_ONLY etag: %v", createProps)
	}
	if gotReq := createUserProp["required"].([]any); len(gotReq) != 1 || gotReq[0] != "email" {
		t.Fatalf("CreateUser user.required = %v, want [email]", gotReq)
	}
	pwdSchema := schemas["admin_create_user"]["properties"].(map[string]any)["password"].(map[string]any)
	if pwdSchema["minLength"] != float64(8) || pwdSchema["maxLength"] != float64(128) {
		t.Fatalf("password validate rules = %v, want minLength=8 maxLength=128", pwdSchema)
	}
	uidSchema := schemas["admin_create_user"]["properties"].(map[string]any)["userId"].(map[string]any)
	if _, hasStrictPattern := uidSchema["pattern"]; hasStrictPattern {
		t.Fatalf("IGNORE_IF_ZERO_VALUE field must not emit strict pattern: %v", uidSchema)
	}

	updateUserProp := schemas["admin_update_user"]["properties"].(map[string]any)["user"].(map[string]any)
	updateProps := updateUserProp["properties"].(map[string]any)
	if _, hasName := updateProps["name"]; !hasName {
		t.Fatalf("UpdateUser user schema must retain IDENTIFIER name: %v", updateProps)
	}
	if _, hasEtag := updateProps["etag"]; !hasEtag {
		t.Fatalf("UpdateUser user schema must retain etag for concurrency control: %v", updateProps)
	}
	if _, hasUserID := updateProps["userId"]; hasUserID {
		t.Fatalf("UpdateUser user schema must still omit non-etag OUTPUT_ONLY userId: %v", updateProps)
	}
	if gotReq := updateUserProp["required"].([]any); len(gotReq) != 1 || gotReq[0] != "name" {
		t.Fatalf("UpdateUser user.required = %v, want [name] (not Create-time email)", gotReq)
	}
	maskDesc, _ := schemas["admin_update_user"]["properties"].(map[string]any)["updateMask"].(map[string]any)["description"].(string)
	if !strings.Contains(maskDesc, "lowerCamelCase") {
		t.Fatalf("FieldMask description = %q, want lowerCamelCase note", maskDesc)
	}

	getNameDesc, _ := schemas["admin_get_user"]["properties"].(map[string]any)["name"].(map[string]any)["description"].(string)
	if !strings.Contains(getNameDesc, `"users/{user}"`) {
		t.Fatalf("GetUser.name description = %q, want resource pattern users/{user}", getNameDesc)
	}
}

func extractGeneratedSchemas(t *testing.T, src string) map[string]map[string]any {
	t.Helper()
	out := make(map[string]map[string]any)
	var currentName string
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Name: ") {
			quoted := strings.TrimSuffix(strings.TrimPrefix(line, "Name: "), ",")
			_ = json.Unmarshal([]byte(quoted), &currentName)
		}
		if strings.HasPrefix(line, "InputSchema: json.RawMessage(") {
			quoted := strings.TrimSuffix(strings.TrimPrefix(line, "InputSchema: json.RawMessage("), "),")
			var rawStr string
			if err := json.Unmarshal([]byte(quoted), &rawStr); err != nil {
				t.Fatalf("unquote InputSchema: %v", err)
			}
			var schema map[string]any
			if err := json.Unmarshal([]byte(rawStr), &schema); err != nil {
				t.Fatalf("unmarshal InputSchema: %v", err)
			}
			out[currentName] = schema
		}
	}
	return out
}

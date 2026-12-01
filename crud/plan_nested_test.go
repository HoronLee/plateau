package crud

import (
	"reflect"
	"sort"
	"testing"

	annotations "google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

func TestScanFieldsIgnoresNestedIdentifierAndPropagatesAncestorOutputOnly(t *testing.T) {
	t.Parallel()

	fieldOpts := func(behaviors ...annotations.FieldBehavior) *descriptorpb.FieldOptions {
		opts := &descriptorpb.FieldOptions{}
		proto.SetExtension(opts, annotations.E_FieldBehavior, behaviors)
		return opts
	}

	fileProto := &descriptorpb.FileDescriptorProto{
		Name:    new("test/v1/post.proto"),
		Package: new("test.v1"),
		Syntax:  new("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: new("Category"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:    new("name"),
						Number:  new(int32(1)),
						Label:   descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:    descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						Options: fieldOpts(annotations.FieldBehavior_IDENTIFIER),
					},
					{
						Name:    new("slug"),
						Number:  new(int32(2)),
						Label:   descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:    descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						Options: fieldOpts(annotations.FieldBehavior_OPTIONAL),
					},
				},
			},
			{
				Name: new("Author"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:   new("display_name"),
						Number: new(int32(1)),
						Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:   descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
					},
				},
			},
			{
				Name: new("Post"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:    new("name"),
						Number:  new(int32(1)),
						Label:   descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:    descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						Options: fieldOpts(annotations.FieldBehavior_IDENTIFIER),
					},
					{
						Name:    new("title"),
						Number:  new(int32(2)),
						Label:   descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:    descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						Options: fieldOpts(annotations.FieldBehavior_REQUIRED),
					},
					{
						Name:     new("category_detail"),
						Number:   new(int32(3)),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".test.v1.Category"),
						Options:  fieldOpts(annotations.FieldBehavior_OUTPUT_ONLY),
					},
					{
						Name:     new("owner"),
						Number:   new(int32(4)),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: new(".test.v1.Author"),
						Options:  fieldOpts(annotations.FieldBehavior_OUTPUT_ONLY),
					},
				},
			},
		},
	}

	fd, err := protodesc.NewFile(fileProto, nil)
	if err != nil {
		t.Fatalf("protodesc.NewFile: %v", err)
	}
	postDesc := fd.Messages().ByName("Post")

	plan := &ResourcePlan[proto.Message]{
		descriptor: postDesc,
		fields:     make(map[string]FieldPlan),
	}
	var identifiers []protoreflect.FieldDescriptor
	scanFields(plan.fields, postDesc, "", map[protoreflect.FullName]bool{}, &identifiers)

	if len(identifiers) != 1 || identifiers[0].Name() != "name" {
		t.Fatalf("identifiers = %v, want single top-level 'name'", identifiers)
	}

	var writable []string
	for path, field := range plan.fields {
		if plan.isWritablePath(path, field) {
			writable = append(writable, path)
		}
	}
	sort.Strings(writable)
	if !reflect.DeepEqual(writable, []string{"title"}) {
		t.Fatalf("writablePaths = %v, want [title]", writable)
	}
}

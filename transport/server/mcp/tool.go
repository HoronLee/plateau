package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	mcppb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/mcp/v1"
	security "github.com/Servora-Kit/plateau/security"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/transport"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// ProtoMessagePtr constrains pointer types *T that implement proto.Message.
type ProtoMessagePtr[T any] interface {
	*T
	proto.Message
}

// ProtoToolSpec describes a generated Proto RPC exposed as an MCP tool.
type ProtoToolSpec struct {
	Name        string
	Description string
	Operation   string
	Safety      mcppb.ToolSafety
	InputSchema json.RawMessage
}

// RegisterProtoMethod registers a generated Proto unary RPC on s and routes tool calls
// through Kratos server middlewares with ProtoJSON argument/response encoding.
func RegisterProtoMethod[Req any, P ProtoMessagePtr[Req], Resp proto.Message](
	s *Server,
	spec ProtoToolSpec,
	call func(context.Context, P) (Resp, error),
) {
	schema := spec.InputSchema
	if len(bytes.TrimSpace(schema)) == 0 {
		schema = json.RawMessage(`{"type":"object"}`)
	}

	tool := &mcp.Tool{
		Name:        spec.Name,
		Description: spec.Description,
		Annotations: annotationsForSafety(spec.Safety),
		InputSchema: schema,
	}

	s.mu.Lock()
	s.toolOperations[spec.Name] = spec.Operation
	s.mu.Unlock()

	chain := middleware.Chain(s.middlewares...)
	s.mcpServer.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		authn, ok := bearerAuthFromExtra(req.Extra)
		if !ok {
			return toolErrorResult(errors.New("UNAUTHENTICATED: missing verified actor")), nil
		}

		msg := P(new(Req))
		if raw := bytes.TrimSpace(req.Params.Arguments); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
			if err := (protojson.UnmarshalOptions{DiscardUnknown: false}).Unmarshal(raw, msg); err != nil {
				return toolErrorResult(fmt.Errorf("INVALID_ARGUMENT: invalid tool arguments: %w", err)), nil
			}
		}

		var reqHeader http.Header
		if req.Extra != nil {
			reqHeader = req.Extra.Header
		}
		callCtx := withBearerAuth(ctx, authn)
		callCtx = transport.NewServerContext(callCtx, newTransporter(s.resourceURL, spec.Operation, reqHeader))

		h := func(innerCtx context.Context, in any) (any, error) {
			return call(innerCtx, in.(P))
		}
		if len(s.middlewares) > 0 {
			h = chain(h)
		}

		out, err := h(callCtx, msg)
		if err != nil {
			return toolErrorResult(errors.New(formatToolError(err))), nil
		}

		var payload []byte
		if respMsg, ok := out.(proto.Message); ok && respMsg != nil && respMsg.ProtoReflect().IsValid() {
			marshaled, marshalErr := (protojson.MarshalOptions{UseProtoNames: false}).Marshal(respMsg)
			if marshalErr != nil {
				return nil, fmt.Errorf("marshal proto tool output: %w", marshalErr)
			}
			payload = marshaled
		} else {
			payload = []byte("{}")
		}

		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: string(payload)}},
		}, nil
	})
}

// AddTool registers a non-Proto typed Go tool on s while propagating the verified
// Plateau Actor and ClientID into ctx.
func AddTool[In, Out any](s *Server, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	mcp.AddTool(s.mcpServer, t, func(ctx context.Context, req *mcp.CallToolRequest, input In) (*mcp.CallToolResult, Out, error) {
		var zero Out
		authn, ok := bearerAuthFromExtra(req.Extra)
		if !ok {
			return toolErrorResult(errors.New("UNAUTHENTICATED: missing verified actor")), zero, nil
		}
		return h(withBearerAuth(ctx, authn), req, input)
	})
}

type whoamiOutput struct {
	ActorType string `json:"actorType" jsonschema:"Authenticated Plateau actor type"`
	ActorID   string `json:"actorId" jsonschema:"Authenticated Plateau actor identifier"`
	ClientID  string `json:"clientId,omitempty" jsonschema:"Authenticated OAuth 2.1 client identifier"`
}

func registerWhoamiTool(s *Server) {
	AddTool(s, &mcp.Tool{
		Name:        "whoami",
		Description: "Return the authenticated Plateau actor identity and OAuth client identifier.",
		Annotations: annotationsForSafety(mcppb.ToolSafety_TOOL_SAFETY_READ_ONLY),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, whoamiOutput, error) {
		actor, _ := security.ActorFrom(ctx)
		clientID, _ := security.ClientIDFrom(ctx)
		return nil, whoamiOutput{
			ActorType: string(actor.Type),
			ActorID:   actor.ID,
			ClientID:  clientID,
		}, nil
	})
}

func annotationsForSafety(safety mcppb.ToolSafety) *mcp.ToolAnnotations {
	closedWorld := false
	if safety == mcppb.ToolSafety_TOOL_SAFETY_READ_ONLY {
		return &mcp.ToolAnnotations{
			ReadOnlyHint:  true,
			OpenWorldHint: &closedWorld,
		}
	}
	destructive := safety == mcppb.ToolSafety_TOOL_SAFETY_DESTRUCTIVE
	return &mcp.ToolAnnotations{
		ReadOnlyHint:    false,
		DestructiveHint: &destructive,
		IdempotentHint:  safety == mcppb.ToolSafety_TOOL_SAFETY_IDEMPOTENT,
		OpenWorldHint:   &closedWorld,
	}
}

func toolErrorResult(err error) *mcp.CallToolResult {
	var res mcp.CallToolResult
	res.SetError(err)
	return &res
}

func formatToolError(err error) string {
	se, ok := errors.AsType[*kerrors.Error](err)
	if !ok {
		if errors.Is(err, context.Canceled) {
			return "CANCELED: request canceled"
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return "DEADLINE_EXCEEDED: deadline exceeded"
		}
		se = kerrors.FromError(err)
	}
	if se == nil {
		return "INTERNAL: internal server error"
	}
	reason := strings.TrimSpace(se.Reason)
	if reason == "" || reason == kerrors.UnknownReason {
		if text := http.StatusText(int(se.Code)); text != "" && se.Code < 500 {
			reason = strings.ReplaceAll(strings.ToUpper(text), " ", "_")
		} else if se.Code == http.StatusServiceUnavailable {
			reason = "UNAVAILABLE"
		} else if se.Code == http.StatusGatewayTimeout {
			reason = "GATEWAY_TIMEOUT"
		} else {
			reason = "INTERNAL"
		}
	}
	if se.Code > 0 && se.Code < 500 && strings.TrimSpace(se.Message) != "" {
		return reason + ": " + se.Message
	}
	if se.Code == http.StatusServiceUnavailable {
		return reason + ": service unavailable"
	}
	if se.Code == http.StatusGatewayTimeout {
		return reason + ": gateway timeout"
	}
	return reason + ": internal server error"
}

var _ transport.Transporter = (*mcpTransporter)(nil)

type mcpTransporter struct {
	endpoint    string
	operation   string
	reqHeader   httpHeaderCarrier
	replyHeader httpHeaderCarrier
}

func newTransporter(endpoint, operation string, reqHeader http.Header) *mcpTransporter {
	return &mcpTransporter{
		endpoint:    endpoint,
		operation:   operation,
		reqHeader:   httpHeaderCarrier(reqHeader.Clone()),
		replyHeader: httpHeaderCarrier(make(http.Header)),
	}
}

func (t *mcpTransporter) Kind() transport.Kind            { return Kind }
func (t *mcpTransporter) Endpoint() string                { return t.endpoint }
func (t *mcpTransporter) Operation() string               { return t.operation }
func (t *mcpTransporter) RequestHeader() transport.Header { return t.reqHeader }
func (t *mcpTransporter) ReplyHeader() transport.Header   { return t.replyHeader }

type httpHeaderCarrier http.Header

func (h httpHeaderCarrier) Get(key string) string      { return http.Header(h).Get(key) }
func (h httpHeaderCarrier) Set(key, value string)      { http.Header(h).Set(key, value) }
func (h httpHeaderCarrier) Add(key, value string)      { http.Header(h).Add(key, value) }
func (h httpHeaderCarrier) Values(key string) []string { return http.Header(h).Values(key) }
func (h httpHeaderCarrier) Keys() []string {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	return keys
}

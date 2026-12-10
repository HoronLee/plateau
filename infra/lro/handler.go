package lro

import (
	"context"
	"errors"
	"time"

	lrov1 "github.com/HoronLee/plateau/api/gen/go/plateau/lro/v1"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"google.golang.org/protobuf/proto"
)

const watchFallbackPollInterval = 10 * time.Second

// WatchStream is satisfied by any generated gRPC or Kratos HTTP SSE
// <Service>_WatchOperationServer stream returning stream plateau.lro.v1.Operation.
type WatchStream interface {
	Context() context.Context
	Send(*lrov1.Operation) error
}

// Handler serves backend-neutral GetOperation, ListOperations, CancelOperation,
// and WatchOperation RPCs for a service's configured PatternMode.
type Handler struct {
	mgr  *Manager
	mode PatternMode
}

// NewHandler constructs a shared Operation RPC handler bound to m under mode.
func (m *Manager) NewHandler(mode PatternMode) *Handler {
	return &Handler{
		mgr:  m,
		mode: mode,
	}
}

// GetOperation returns a single operation scoped to the resource pattern of h.
func (h *Handler) GetOperation(ctx context.Context, req *lrov1.GetOperationRequest) (*lrov1.Operation, error) {
	scope, opID, err := parseScopedOperationName(h.mode, req.GetName())
	if err != nil {
		return nil, err
	}
	return h.mgr.getScopedOperation(ctx, scope, opID, req.GetName())
}

// ListOperations paginates, filters, and sorts operations within req.GetParent()
// reusing Plateau's crud.ResourcePlan and entcrud.List engine.
func (h *Handler) ListOperations(ctx context.Context, req *lrov1.ListOperationsRequest) (*lrov1.ListOperationsResponse, error) {
	scope, collection, err := parseScopedParent(h.mode, req.GetParent())
	if err != nil {
		return nil, err
	}
	return h.mgr.listScopedOperations(ctx, scope, collection, req)
}

// CancelOperation initiates two-phase cooperative cancellation for req.GetName().
func (h *Handler) CancelOperation(ctx context.Context, req *lrov1.CancelOperationRequest) (*lrov1.Operation, error) {
	scope, opID, err := parseScopedOperationName(h.mode, req.GetName())
	if err != nil {
		return nil, err
	}
	return h.mgr.cancelScopedOperation(ctx, scope, opID, req.GetName())
}

// WatchOperation streams operation state and progress snapshots via Subscribe-before-Check
// until the operation reaches a terminal state (SUCCEEDED, FAILED, or CANCELLED).
func (h *Handler) WatchOperation(req *lrov1.WatchOperationRequest, stream WatchStream) error {
	ctx, cancel := svrhttp.StreamContext(stream.Context())
	defer cancel()
	scope, opID, err := parseScopedOperationName(h.mode, req.GetName())
	if err != nil {
		return err
	}

	notifyCh, unsubscribe, err := h.mgr.notifier.Subscribe(ctx, opID)
	if err != nil {
		return err
	}
	defer unsubscribe()

	initial, err := h.mgr.getScopedOperation(ctx, scope, opID, req.GetName())
	if err != nil {
		return err
	}
	if err := stream.Send(initial); err != nil {
		return err
	}
	if IsTerminalState(initial.GetState()) {
		return nil
	}

	lastSent := initial
	ticker := time.NewTicker(watchFallbackPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil
			}
			return ctx.Err()
		case <-notifyCh:
		case <-ticker.C:
		}

		current, err := h.mgr.getScopedOperation(ctx, scope, opID, req.GetName())
		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil
			}
			return err
		}
		if !proto.Equal(lastSent, current) {
			if err := stream.Send(current); err != nil {
				return err
			}
			lastSent = current
		}
		if IsTerminalState(current.GetState()) {
			return nil
		}
	}
}

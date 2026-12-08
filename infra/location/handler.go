// Package location provides a backend-neutral read-only handler for Google Cloud Locations
// (google.cloud.location.Locations) scoped to tenant projects.
package location

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	"go.einride.tech/aip/resourcename"
	locationpb "google.golang.org/genproto/googleapis/cloud/location"
	"google.golang.org/protobuf/types/known/anypb"
)

const (
	projectPattern  = "projects/{project}"
	locationPattern = "projects/{project}/locations/{location}"

	defaultPageSize = 100
	maxPageSize     = 1000

	reasonInvalidArgument = "INVALID_ARGUMENT"
	reasonNotFound        = "NOT_FOUND"
	reasonInternal        = "INTERNAL"
)

// Descriptor describes one available location exposed by an infrastructure backend.
type Descriptor struct {
	LocationID  string
	DisplayName string
	Labels      map[string]string
}

// Provider supplies available locations filtered by cloud product identifier.
type Provider interface {
	ListLocations(product string) []Descriptor
	GetLocation(locationID, product string) (Descriptor, bool)
}

// MetadataBuilder builds optional product-specific metadata packed into Location.metadata.
type MetadataBuilder func(desc Descriptor) (*anypb.Any, error)

// Option configures a Handler.
type Option func(*Handler)

// WithMetadataBuilder registers a per-location product metadata builder.
func WithMetadataBuilder(fn MetadataBuilder) Option {
	return func(h *Handler) {
		h.metadataBuilder = fn
	}
}

// Handler serves read-only ListLocations and GetLocation RPCs backed by a Provider.
type Handler struct {
	provider        Provider
	product         string
	metadataBuilder MetadataBuilder
}

// NewHandler constructs a read-only Locations handler for one regional cloud product.
func NewHandler(provider Provider, product string, opts ...Option) (*Handler, error) {
	if provider == nil {
		return nil, errors.New("location: provider is nil")
	}
	trimmedProduct := strings.TrimSpace(product)
	if trimmedProduct == "" {
		return nil, errors.New("location: product is required")
	}
	h := &Handler{
		provider: provider,
		product:  trimmedProduct,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(h)
		}
	}
	return h, nil
}

// ListLocations lists locations enabled for the handler's product under projects/{project}.
func (h *Handler) ListLocations(_ context.Context, req *locationpb.ListLocationsRequest) (*locationpb.ListLocationsResponse, error) {
	var projectID string
	if err := scanRelativeResourceName(req.GetName(), projectPattern, &projectID); err != nil {
		return nil, kerrors.BadRequest(reasonInvalidArgument, fmt.Sprintf("invalid parent project name: %v", err))
	}

	pageSize := int(req.GetPageSize())
	if pageSize < 0 {
		return nil, kerrors.BadRequest(reasonInvalidArgument, "page_size must not be negative")
	}
	if pageSize == 0 {
		pageSize = defaultPageSize
	} else if pageSize > maxPageSize {
		pageSize = maxPageSize
	}

	filterLocationID, normalizedFilter, err := parseLocationFilter(req.GetFilter())
	if err != nil {
		return nil, kerrors.BadRequest(reasonInvalidArgument, err.Error())
	}

	var afterID string
	if token := req.GetPageToken(); token != "" {
		afterID, err = decodePageToken(token, h.product, projectID, normalizedFilter)
		if err != nil {
			return nil, kerrors.BadRequest(reasonInvalidArgument, "invalid page_token")
		}
	}

	items := slices.Clone(h.provider.ListLocations(h.product))
	slices.SortFunc(items, func(a, b Descriptor) int {
		return strings.Compare(a.LocationID, b.LocationID)
	})

	filtered := make([]Descriptor, 0, len(items))
	for _, item := range items {
		if filterLocationID != "" && item.LocationID != filterLocationID {
			continue
		}
		if afterID != "" && item.LocationID <= afterID {
			continue
		}
		filtered = append(filtered, item)
	}

	var nextToken string
	if len(filtered) > pageSize {
		last := filtered[pageSize-1].LocationID
		filtered = filtered[:pageSize]
		nextToken, err = encodePageToken(pageCursor{
			Product: h.product,
			Project: projectID,
			Filter:  normalizedFilter,
			After:   last,
		})
		if err != nil {
			return nil, kerrors.InternalServer(reasonInternal, "encode page_token failed")
		}
	}

	locations := make([]*locationpb.Location, 0, len(filtered))
	for _, item := range filtered {
		pb, buildErr := h.toProto(projectID, item)
		if buildErr != nil {
			return nil, buildErr
		}
		locations = append(locations, pb)
	}

	return &locationpb.ListLocationsResponse{
		Locations:     locations,
		NextPageToken: nextToken,
	}, nil
}

// GetLocation retrieves a single location by canonical resource name projects/{project}/locations/{location}.
func (h *Handler) GetLocation(_ context.Context, req *locationpb.GetLocationRequest) (*locationpb.Location, error) {
	var projectID, locationID string
	if err := scanRelativeResourceName(req.GetName(), locationPattern, &projectID, &locationID); err != nil {
		return nil, kerrors.BadRequest(reasonInvalidArgument, fmt.Sprintf("invalid location resource name: %v", err))
	}

	desc, ok := h.provider.GetLocation(locationID, h.product)
	if !ok {
		return nil, kerrors.NotFound(reasonNotFound, fmt.Sprintf("location %q not found", locationID))
	}
	return h.toProto(projectID, desc)
}

func (h *Handler) toProto(projectID string, desc Descriptor) (*locationpb.Location, error) {
	displayName := desc.DisplayName
	if displayName == "" {
		displayName = desc.LocationID
	}
	var metadata *anypb.Any
	if h.metadataBuilder != nil {
		var err error
		metadata, err = h.metadataBuilder(Descriptor{
			LocationID:  desc.LocationID,
			DisplayName: displayName,
			Labels:      maps.Clone(desc.Labels),
		})
		if err != nil {
			return nil, kerrors.InternalServer(reasonInternal, "build location metadata failed")
		}
	}
	return &locationpb.Location{
		Name:        resourcename.Sprint(locationPattern, projectID, desc.LocationID),
		LocationId:  desc.LocationID,
		DisplayName: displayName,
		Labels:      maps.Clone(desc.Labels),
		Metadata:    metadata,
	}, nil
}

func scanRelativeResourceName(value, pattern string, dst ...*string) error {
	if value == "" || strings.HasPrefix(value, "/") || strings.HasSuffix(value, "/") {
		return errors.New("must be a non-empty relative resource name without leading or trailing '/'")
	}
	if err := resourcename.Sscan(value, pattern, dst...); err != nil {
		return err
	}
	for _, seg := range dst {
		if *seg == "" || strings.Contains(*seg, "/") || *seg == resourcename.Wildcard {
			return errors.New("resource name segment must not be empty or wildcard '-'")
		}
	}
	return nil
}

func parseLocationFilter(raw string) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", nil
	}
	lhs, rhs, ok := strings.Cut(trimmed, "=")
	if !ok {
		return "", "", fmt.Errorf("unsupported filter %q; only location_id=\"<id>\" is supported", raw)
	}
	field := strings.TrimSpace(lhs)
	if field != "location_id" && field != "locationId" {
		return "", "", fmt.Errorf("unsupported filter field %q; only location_id is supported", field)
	}
	valExpr := strings.TrimSpace(rhs)
	if len(valExpr) < 2 || valExpr[0] != '"' || valExpr[len(valExpr)-1] != '"' {
		return "", "", errors.New("filter value must be a double-quoted string")
	}
	val, err := strconv.Unquote(valExpr)
	if err != nil || strings.TrimSpace(val) == "" {
		return "", "", errors.New("invalid quoted filter value")
	}
	return val, "location_id=" + strconv.Quote(val), nil
}

type pageCursor struct {
	Product string `json:"p"`
	Project string `json:"proj"`
	Filter  string `json:"f,omitempty"`
	After   string `json:"a"`
}

func encodePageToken(c pageCursor) (string, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodePageToken(token, product, project, filter string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return "", err
	}
	var c pageCursor
	if err := json.Unmarshal(raw, &c); err != nil {
		return "", err
	}
	if c.Product != product || c.Project != project || c.Filter != filter || c.After == "" {
		return "", errors.New("page_token does not match request scope")
	}
	return c.After, nil
}

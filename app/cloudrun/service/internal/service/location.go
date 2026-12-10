package service

import (
	"context"
	"fmt"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	locationv1 "github.com/HoronLee/plateau/api/gen/go/plateau/location/v1"
	"github.com/HoronLee/plateau/infra/location"
)

// LocationService adapts the shared read-only infra/location Handler to plateau.cloudrun.v1.LocationServiceServer.
type LocationService struct {
	cloudrunv1.UnimplementedLocationServiceServer
	handler *location.Handler
}

// NewLocationService constructs LocationService.
func NewLocationService(handler *location.Handler) (*LocationService, error) {
	if handler == nil {
		return nil, fmt.Errorf("cloudrun location service: handler is nil")
	}
	return &LocationService{handler: handler}, nil
}

func (s *LocationService) ListLocations(ctx context.Context, req *locationv1.ListLocationsRequest) (*locationv1.ListLocationsResponse, error) {
	return s.handler.ListLocations(ctx, req)
}

func (s *LocationService) GetLocation(ctx context.Context, req *locationv1.GetLocationRequest) (*locationv1.Location, error) {
	return s.handler.GetLocation(ctx, req)
}

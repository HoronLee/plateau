package location_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	locationv1 "github.com/HoronLee/plateau/api/gen/go/plateau/location/v1"
	"github.com/HoronLee/plateau/infra/location"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/stretchr/testify/require"
)

type staticProvider struct {
	byProduct map[string][]location.Descriptor
}

func (s staticProvider) ListLocations(product string) []location.Descriptor {
	return s.byProduct[product]
}

func (s staticProvider) GetLocation(locationID, product string) (location.Descriptor, bool) {
	for _, item := range s.byProduct[product] {
		if item.LocationID == locationID {
			return item, true
		}
	}
	return location.Descriptor{}, false
}

func TestNewHandlerValidation(t *testing.T) {
	t.Parallel()

	_, err := location.NewHandler(nil, "cloudrun")
	require.Error(t, err)

	_, err = location.NewHandler(staticProvider{}, "   ")
	require.Error(t, err)
}

func TestHandlerListAndGetLocations(t *testing.T) {
	t.Parallel()

	provider := staticProvider{
		byProduct: map[string][]location.Descriptor{
			"cloudrun": {
				{LocationID: "us-central1", DisplayName: "US Central", Labels: map[string]string{"tier": "standard"}},
				{LocationID: "asia-east1", DisplayName: "Asia East", Labels: map[string]string{"tier": "premium"}},
				{LocationID: "europe-west1"},
			},
			"cloudsql": {
				{LocationID: "asia-east1", DisplayName: "Asia East"},
			},
		},
	}

	h, err := location.NewHandler(provider, "cloudrun", location.WithMetadataBuilder(func(desc location.Descriptor) (map[string]string, error) {
		return map[string]string{"domain": "https://" + desc.LocationID + ".run.plateau.localhost"}, nil
	}))
	require.NoError(t, err)

	ctx := context.Background()

	// Paginate page 1 (page_size=2) — sorted ascending by LocationID.
	page1, err := h.ListLocations(ctx, &locationv1.ListLocationsRequest{
		Parent:   "projects/019ae38f-1234-7abc-89de-0123456789ab",
		PageSize: 2,
	})
	require.NoError(t, err)
	require.Len(t, page1.GetLocations(), 2)
	require.NotEmpty(t, page1.GetNextPageToken())
	require.Equal(t, "projects/019ae38f-1234-7abc-89de-0123456789ab/locations/asia-east1", page1.GetLocations()[0].GetName())
	require.Equal(t, "asia-east1", page1.GetLocations()[0].GetLocationId())
	require.Equal(t, "Asia East", page1.GetLocations()[0].GetDisplayName())
	require.Equal(t, map[string]string{"tier": "premium"}, page1.GetLocations()[0].GetLabels())
	require.Equal(t, map[string]string{"domain": "https://asia-east1.run.plateau.localhost"}, page1.GetLocations()[0].GetMetadata())

	// Display name fallback to LocationID when omitted.
	require.Equal(t, "europe-west1", page1.GetLocations()[1].GetDisplayName())

	// Paginate page 2.
	page2, err := h.ListLocations(ctx, &locationv1.ListLocationsRequest{
		Parent:    "projects/019ae38f-1234-7abc-89de-0123456789ab",
		PageSize:  2,
		PageToken: page1.GetNextPageToken(),
	})
	require.NoError(t, err)
	require.Len(t, page2.GetLocations(), 1)
	require.Empty(t, page2.GetNextPageToken())
	require.Equal(t, "us-central1", page2.GetLocations()[0].GetLocationId())

	// Reusing page_token on a different project is rejected with 400.
	_, err = h.ListLocations(ctx, &locationv1.ListLocationsRequest{
		Parent:    "projects/another-project",
		PageToken: page1.GetNextPageToken(),
	})
	requireStatusCode(t, err, http.StatusBadRequest)

	// Deterministic location_id filter.
	filtered, err := h.ListLocations(ctx, &locationv1.ListLocationsRequest{
		Parent: "projects/proj-1",
		Filter: `location_id = "europe-west1"`,
	})
	require.NoError(t, err)
	require.Len(t, filtered.GetLocations(), 1)
	require.Equal(t, "europe-west1", filtered.GetLocations()[0].GetLocationId())

	// GetLocation hit and 404 miss.
	loc, err := h.GetLocation(ctx, &locationv1.GetLocationRequest{
		Name: "projects/proj-1/locations/asia-east1",
	})
	require.NoError(t, err)
	require.Equal(t, "projects/proj-1/locations/asia-east1", loc.GetName())

	_, err = h.GetLocation(ctx, &locationv1.GetLocationRequest{
		Name: "projects/proj-1/locations/nonexistent",
	})
	requireStatusCode(t, err, http.StatusNotFound)

	// Product isolation: cloudsql only sees asia-east1, not us-central1.
	sqlHandler, err := location.NewHandler(provider, "cloudsql")
	require.NoError(t, err)
	_, err = sqlHandler.GetLocation(ctx, &locationv1.GetLocationRequest{
		Name: "projects/proj-1/locations/us-central1",
	})
	requireStatusCode(t, err, http.StatusNotFound)
}

func TestHandlerInvalidArgumentsAndMetadataError(t *testing.T) {
	t.Parallel()

	provider := staticProvider{
		byProduct: map[string][]location.Descriptor{
			"cloudrun": {{LocationID: "local"}},
		},
	}
	h, err := location.NewHandler(provider, "cloudrun")
	require.NoError(t, err)
	ctx := context.Background()

	for _, badParent := range []string{
		"",
		"locations",
		"/projects/p1",
		"projects/p1/",
		"projects/-",
		"projects/p1/locations/local",
	} {
		_, err := h.ListLocations(ctx, &locationv1.ListLocationsRequest{Parent: badParent})
		requireStatusCode(t, err, http.StatusBadRequest)
	}

	for _, badName := range []string{
		"",
		"locations/local",
		"/projects/p1/locations/local",
		"projects/p1/locations/local/",
		"projects/-/locations/local",
		"projects/p1/locations/-",
	} {
		_, err := h.GetLocation(ctx, &locationv1.GetLocationRequest{Name: badName})
		requireStatusCode(t, err, http.StatusBadRequest)
	}

	_, err = h.ListLocations(ctx, &locationv1.ListLocationsRequest{
		Parent:   "projects/p1",
		PageSize: -1,
	})
	requireStatusCode(t, err, http.StatusBadRequest)

	_, err = h.ListLocations(ctx, &locationv1.ListLocationsRequest{
		Parent: "projects/p1",
		Filter: "display_name=Local",
	})
	requireStatusCode(t, err, http.StatusBadRequest)

	_, err = h.ListLocations(ctx, &locationv1.ListLocationsRequest{
		Parent:    "projects/p1",
		PageToken: "not-valid-base64!!!",
	})
	requireStatusCode(t, err, http.StatusBadRequest)

	failingHandler, err := location.NewHandler(provider, "cloudrun", location.WithMetadataBuilder(func(location.Descriptor) (map[string]string, error) {
		return nil, errors.New("boom")
	}))
	require.NoError(t, err)
	_, err = failingHandler.GetLocation(ctx, &locationv1.GetLocationRequest{
		Name: "projects/p1/locations/local",
	})
	requireStatusCode(t, err, http.StatusInternalServerError)
}

func requireStatusCode(t *testing.T, err error, want int) {
	t.Helper()
	require.Error(t, err)
	se := kerrors.FromError(err)
	require.NotNil(t, se)
	require.Equal(t, int32(want), se.Code)
}

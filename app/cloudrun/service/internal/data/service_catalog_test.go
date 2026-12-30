package data

import (
	"path/filepath"
	"testing"

	entsql "entgo.io/ent/dialect/sql"
	v1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	entmodel "github.com/HoronLee/plateau/app/cloudrun/service/internal/data/ent"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

func TestCatalogRouteReservation(t *testing.T) {
	// NewDBClient runs Ent migration on the shared schema descriptors. Finish
	// both opens before parallel enttest clients clone those descriptors.
	ctx := t.Context()
	dsn := "file:" + filepath.Join(t.TempDir(), "catalog.db") + "?_fk=1&_busy_timeout=5000"
	open := func() (*entmodel.Client, biz.ServiceRepo, func()) {
		t.Helper()
		drv, err := entsql.Open("sqlite3", dsn)
		require.NoError(t, err)
		client, closeDB, err := NewDBClient(drv)
		require.NoError(t, err)
		repo, err := NewServiceRepo(&Data{ent: client})
		require.NoError(t, err)
		return client, repo, closeDB
	}
	client, repo, closeDB := open()
	name := v1.NewServiceName("shop", "local", "api")
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, uid := range []string{"first", "second"} {
		go func() {
			<-start
			_, err := repo.CreateCatalog(ctx, name, &v1.Service{Uid: uid, Etag: uid})
			results <- err
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	require.NoError(t, a)
	require.ErrorIs(t, b, biz.ErrAlreadyExists)
	winner, err := client.Service.Query().Only(ctx)
	require.NoError(t, err)
	require.Equal(t, RouteCode(name.Project, name.Location), winner.RouteCode)
	closeDB()

	client, repo, closeDB = open()
	defer closeDB()
	persisted, err := repo.GetCatalog(ctx, name)
	require.NoError(t, err)
	require.Equal(t, winner.ID, persisted.GetUid())
	_, err = repo.CreateCatalog(ctx, name, &v1.Service{Uid: "duplicate", Etag: "dup"})
	require.ErrorIs(t, err, biz.ErrAlreadyExists)

	// Occupy the exact deterministic candidate code without a probabilistic hash search.
	candidate := v1.NewServiceName("other", "local", name.Service)
	code := RouteCode(candidate.Project, candidate.Location)
	reserved, err := client.Service.Create().SetID("reserved").SetProjectID("third").SetLocationID("remote").
		SetServiceID(candidate.Service).SetRouteCode(code).SetEtag("reserved").Save(ctx)
	require.NoError(t, err)
	_, err = repo.CreateCatalog(ctx, candidate, &v1.Service{Uid: "rejected", Etag: "rejected"})
	require.ErrorIs(t, err, biz.ErrConflict)
	require.NotErrorIs(t, err, biz.ErrAlreadyExists)
	_, err = repo.GetCatalog(ctx, candidate)
	require.ErrorIs(t, err, biz.ErrNotFound)
	occupant, err := client.Service.Get(ctx, reserved.ID)
	require.NoError(t, err)
	require.Equal(t, reserved.ProjectID, occupant.ProjectID)
	require.Equal(t, reserved.RouteCode, occupant.RouteCode)
	require.NoError(t, repo.DeleteCatalog(ctx, winner.ID))
	candidate.Service = "worker"
	_, err = repo.CreateCatalog(ctx, candidate, &v1.Service{Uid: "allowed", Etag: "worker"})
	require.NoError(t, err)
	worker, err := client.Service.Get(ctx, "allowed")
	require.NoError(t, err)
	require.Equal(t, code, worker.RouteCode)
}

package ent_test

import (
	"testing"

	"entgo.io/ent"
	"entgo.io/ent/entc/gen"
	"entgo.io/ent/entc/load"
	lroent "github.com/HoronLee/plateau/infra/lro/ent"
	"github.com/stretchr/testify/require"
)

type testOperationSchema struct {
	ent.Schema
}

func (testOperationSchema) Mixin() []ent.Mixin {
	return []ent.Mixin{lroent.OperationMixin{}}
}

func TestOperationMixin17ColumnContract(t *testing.T) {
	t.Parallel()

	raw, err := load.MarshalSchema(testOperationSchema{})
	require.NoError(t, err)
	loaded, err := load.UnmarshalSchema(raw)
	require.NoError(t, err)

	graph, err := gen.NewGraph(&gen.Config{Package: "example.com/ent"}, loaded)
	require.NoError(t, err)

	tables, err := graph.Tables()
	require.NoError(t, err)
	require.Len(t, tables, 1)

	tbl := tables[0]
	require.Equal(t, lroent.Table, tbl.Name)
	require.Len(t, tbl.Columns, 17)

	gotCols := make([]string, len(tbl.Columns))
	for i, col := range tbl.Columns {
		gotCols[i] = col.Name
		require.True(t, lroent.ValidColumn(col.Name), "ValidColumn(%q) must be true", col.Name)
	}
	require.ElementsMatch(t, lroent.Columns, gotCols)
	require.False(t, lroent.ValidColumn("request_hash"))
	require.False(t, lroent.ValidColumn("max_retries"))
	require.False(t, lroent.ValidColumn("retried"))
	require.False(t, lroent.ValidColumn("queue"))
	require.Len(t, tbl.Indexes, 6)
}

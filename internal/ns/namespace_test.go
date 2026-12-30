package ns_test

import (
	"strings"
	"testing"

	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes/fake"
)

func TestSeparateDestinationsForOneProject(t *testing.T) {
	const id = "demo-shop"
	const code = "65erd6a6ooggqdrg"
	c := fake.NewClientset()
	for _, tc := range []struct {
		rule           k8s.ProjectNsRule
		location, want string
	}{
		{ns.DevOps, "", "pdo-" + code},
		{ns.DevOpsCI, "", "pdoi-" + code},
		{ns.CloudRun, "local", "pcr-" + code},
	} {
		space, err := tc.rule.Ensure(t.Context(), c, id, tc.location)
		require.NoError(t, err)
		require.Equal(t, tc.want, space.Name)
		require.Equal(t, tc.location != "", space.Labels[k8s.LabelWorkloadNamespace] == "true")
		other, err := tc.rule.Name("other")
		require.NoError(t, err)
		require.NotEqual(t, space.Name, other)
	}
	for _, env := range []string{"prod", "v2-prod", strings.Repeat("a", 40)} {
		name, err := ns.DevOpsCD.Name(id, env)
		require.NoError(t, err)
		require.Equal(t, "pdod-"+code+"-"+env, name)
	}
}

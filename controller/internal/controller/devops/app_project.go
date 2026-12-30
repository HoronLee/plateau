package devops

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"

	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/infra/k8s"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type argoDestination struct {
	Server    string
	Namespace string
}

type appProjectSyncOptions struct {
	excludeApp      string
	excludeEnv      string
	readyEnv        *devopsv1alpha1.Env
	createIfMissing bool
}

// syncProjectAppProject reconciles the shared project-level Argo CD AppProject aggregating active
// sourceRepos, ready Env destinations, and fixed viewer/editor OIDC group roles.
func syncProjectAppProject(
	ctx context.Context,
	c client.Client,
	pool *k8s.Pool,
	argoNS, projectNS string,
	opts appProjectSyncOptions,
) error {
	key := types.NamespacedName{Namespace: argoNS, Name: projectNS}
	return retry.OnError(retry.DefaultRetry, func(err error) bool {
		return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
	}, func() error {
		space, err := verifyProjectSpace(ctx, c, projectNS)
		if err != nil {
			return err
		}
		if space.UID == "" {
			return fmt.Errorf("management Namespace %q lacks UID", projectNS)
		}
		projectID := space.Annotations[k8s.MetadataKeyProjectID]
		existing := &unstructured.Unstructured{}
		existing.SetGroupVersionKind(argoAppProjectGVK)
		err = c.Get(ctx, key, existing)
		missing := apierrors.IsNotFound(err)
		if missing && !opts.createIfMissing {
			return nil
		}
		if err != nil && !missing {
			return err
		}
		if !missing {
			if err := verifyOwner(existing, space.UID, map[string]string{LabelProjectNamespace: projectNS}); err != nil {
				return fmt.Errorf("ownership conflict for Argo AppProject %q: %w", projectNS, err)
			}
			if !existing.GetDeletionTimestamp().IsZero() {
				return fmt.Errorf("cannot update terminating Argo AppProject %q", projectNS)
			}
		}

		sourceRepos, err := collectProjectDeliverySourceRepos(ctx, c, projectNS, opts.excludeApp)
		if err != nil {
			return err
		}
		destinations, err := collectProjectDestinations(ctx, c, pool, projectNS, projectID, opts.excludeEnv, opts.readyEnv)
		if err != nil {
			return err
		}
		desired := newArgoAppProjectObject(argoNS, projectNS, projectID, sourceRepos, destinations)
		if !missing && reflect.DeepEqual(existing.Object["spec"], desired.Object["spec"]) {
			return nil
		}
		if missing {
			desired.SetAnnotations(map[string]string{k8s.AnnotationOwnerUID: string(space.UID)})
			return c.Create(ctx, desired)
		}
		existing.Object["spec"] = desired.Object["spec"]
		return c.Update(ctx, existing)
	})
}

func currentReady(generation, observed int64, conditions []metav1.Condition) bool {
	ready := meta.FindStatusCondition(conditions, "Ready")
	return observed == generation && ready != nil && ready.ObservedGeneration == generation && ready.Status == metav1.ConditionTrue
}

func activeRepo(conn *devopsv1alpha1.RepoConn) bool {
	if conn.UID == "" || !conn.DeletionTimestamp.IsZero() || !currentReady(conn.Generation, conn.Status.ObservedGeneration, conn.Status.Conditions) {
		return false
	}
	u, err := url.Parse(conn.Spec.RepoURL)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil &&
		u.RawQuery == "" && u.Fragment == "" && !strings.ContainsAny(conn.Spec.RepoURL, "*?[]{}")
}

func collectProjectDeliverySourceRepos(
	ctx context.Context,
	c client.Client,
	projectNS, excludeApp string,
) ([]string, error) {
	var apps devopsv1alpha1.ApplicationList
	if err := c.List(ctx, &apps, client.InNamespace(projectNS)); err != nil {
		return nil, err
	}
	var conns devopsv1alpha1.RepoConnList
	if err := c.List(ctx, &conns, client.InNamespace(projectNS)); err != nil {
		return nil, err
	}
	connURLs := make(map[string]string, len(conns.Items))
	for i := range conns.Items {
		conn := &conns.Items[i]
		if activeRepo(conn) {
			connURLs[conn.Name] = conn.Spec.RepoURL
		}
	}

	repoSet := map[string]struct{}{}
	for i := range apps.Items {
		item := &apps.Items[i]
		if item.Name == excludeApp || !item.DeletionTimestamp.IsZero() || item.Spec.Delivery == nil {
			continue
		}
		for _, target := range item.Spec.Delivery.Targets {
			rawURL := strings.TrimRight(connURLs[target.ConnRef], "/")
			if rawURL == "" {
				continue
			}
			repoSet[rawURL] = struct{}{}
			if !strings.HasSuffix(rawURL, ".git") {
				repoSet[rawURL+".git"] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(repoSet))
	for u := range repoSet {
		out = append(out, u)
	}
	slices.Sort(out)
	return out, nil
}

func collectProjectDestinations(
	ctx context.Context,
	c client.Client,
	pool *k8s.Pool,
	projectNS, projectID, excludeEnv string,
	readyEnv *devopsv1alpha1.Env,
) ([]argoDestination, error) {
	var envs devopsv1alpha1.EnvList
	if err := c.List(ctx, &envs, client.InNamespace(projectNS)); err != nil {
		return nil, err
	}
	out := make([]argoDestination, 0, len(envs.Items))
	for i := range envs.Items {
		env := &envs.Items[i]
		if env.Name == excludeEnv {
			continue
		}
		isReady := currentReady(env.Generation, env.Status.ObservedGeneration, env.Status.Conditions)
		if readyEnv != nil && env.Name == readyEnv.Name && env.UID == readyEnv.UID && env.DeletionTimestamp.IsZero() {
			env = readyEnv
			isReady = true
		}
		if !env.DeletionTimestamp.IsZero() || !isReady {
			continue
		}
		server, err := verifiedEnvServer(ctx, pool, projectID, env)
		if err != nil {
			return nil, err
		}
		out = append(out, argoDestination{Server: server, Namespace: env.Status.TargetNamespace})
	}
	slices.SortFunc(out, func(a, b argoDestination) int {
		if a.Server != b.Server {
			return strings.Compare(a.Server, b.Server)
		}
		return strings.Compare(a.Namespace, b.Namespace)
	})
	return out, nil
}

func verifiedEnvServer(ctx context.Context, pool *k8s.Pool, projectID string, env *devopsv1alpha1.Env) (string, error) {
	cluster, server, _, err := resolveEnvCluster(ctx, pool, env)
	if err != nil {
		return "", fmt.Errorf("environment %q cluster identity could not be verified: %w", env.Name, err)
	}
	expectedName, err := verifyEnvNamespaceBinding(ctx, cluster, projectID, env)
	if err != nil || env.Status.TargetNamespace != expectedName {
		return "", fmt.Errorf("environment %q target namespace %q could not be verified", env.Name, env.Status.TargetNamespace)
	}
	return server, nil
}

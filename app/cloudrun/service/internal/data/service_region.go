package data

import (
	"context"
	"fmt"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
	servingclient "knative.dev/serving/pkg/client/clientset/versioned"
)

// RouteCode derives the 10-character lowercase Base32 public route code for a project and location.
func RouteCode(projectID, locationID string) string {
	return k8s.IdentityCode(projectID, locationID)[:biz.RouteCodeLength]
}

type serviceRegion struct {
	core    kubernetes.Interface
	serving servingclient.Interface
	space   *corev1.Namespace
}

func (d *Data) region(location string) (*serviceRegion, error) {
	core, err := d.pool.ClientFor(location, ns.CloudRun.Product)
	if err != nil {
		return nil, translateK8sError(err)
	}
	serving, err := d.serving.ClientFor(location)
	if err != nil {
		return nil, translateK8sError(err)
	}
	return &serviceRegion{core: core, serving: serving}, nil
}

func (d *Data) existingRegion(ctx context.Context, project, location string) (*serviceRegion, error) {
	region, err := d.region(location)
	if err != nil {
		return nil, err
	}
	region.space, err = ns.CloudRun.Get(ctx, region.core, project, location)
	if err != nil {
		return region, translateK8sError(err)
	}
	return region, nil
}

func (d *Data) liveService(ctx context.Context, name cloudrunv1.ServiceName, catalogUID string) (*serviceRegion, *servingv1.Service, error) {
	region, err := d.existingRegion(ctx, name.Project, name.Location)
	if err != nil {
		return nil, nil, err
	}
	space := region.space.Name
	svc, err := region.serving.ServingV1().Services(space).Get(ctx, name.Service, metav1.GetOptions{})
	if err != nil {
		return nil, nil, translateK8sError(err)
	}
	if !ownedService(svc, space, name, catalogUID) || svc.DeletionTimestamp != nil {
		return nil, nil, fmt.Errorf("%w: Knative Service %s is terminating or ownership changed", biz.ErrConflict, name.Service)
	}
	return region, svc, nil
}

func deleteOptions(obj metav1.Object) metav1.DeleteOptions {
	uid := obj.GetUID()
	if uid == "" {
		return metav1.DeleteOptions{}
	}
	return metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}}
}

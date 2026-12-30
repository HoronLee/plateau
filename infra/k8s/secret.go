package k8s

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	// MetadataDomain is the authoritative Kubernetes label and annotation domain owned by Plateau.
	MetadataDomain = "plateau.dev"

	// LabelSecretType marks Kubernetes Secrets discovered by the multi-cluster pool.
	LabelSecretType = MetadataDomain + "/secret-type"
	// SecretTypeCluster is the required value of LabelSecretType for cluster registration Secrets.
	SecretTypeCluster = "cluster"

	// LabelLocation identifies the canonical location ID (e.g. "asia-east1") represented by a Cluster Secret.
	LabelLocation = MetadataDomain + "/location"
	// LabelInCluster instructs the pool to reuse management cluster credentials for this Cluster Secret.
	LabelInCluster = MetadataDomain + "/in-cluster"
	// LabelCapabilityPrefix prefixes explicit cloud-product whitelist labels (e.g. "capability.plateau.dev/cloudrun": "true").
	LabelCapabilityPrefix = "capability." + MetadataDomain + "/"

	// LabelWorkloadNamespace authorizes cross-namespace HTTPRoute attachment on the data-plane Gateway Listener.
	LabelWorkloadNamespace = MetadataDomain + "/workload-namespace"
	// LabelManagedBy marks Kubernetes resources managed by Plateau control-plane components.
	LabelManagedBy = MetadataDomain + "/managed-by"
	// ManagedByPlateau is the canonical value for LabelManagedBy.
	ManagedByPlateau = "plateau"

	// MetadataKeyProjectID records the owning tenant project_id on workload Namespace annotations (and labels when valid).
	MetadataKeyProjectID = MetadataDomain + "/project-id"
	// MetadataKeyProduct identifies the owning product on every tenant Namespace.
	MetadataKeyProduct = MetadataDomain + "/product"
	// MetadataKeyScope records the product-defined sub-scope ID (e.g. "prod") on scoped workload Namespaces.
	MetadataKeyScope = MetadataDomain + "/scope"
	// AnnotationOwnerUID binds a resource to one incarnation of its source object.
	AnnotationOwnerUID = MetadataDomain + "/owner-uid"

	// AnnotationDisplayName sets a human-readable location display name on a Cluster Secret.
	AnnotationDisplayName = MetadataDomain + "/display-name"
	// AnnotationLocationLabels provides an optional JSON map[string]string exposed on Location.labels.
	AnnotationLocationLabels = MetadataDomain + "/location-labels"

	// SecretDataKubeconfig is the primary Secret data key holding standard kubeconfig YAML bytes.
	SecretDataKubeconfig = "kubeconfig"
	// SecretDataClusterAPIValue is the fallback Secret data key compatible with Cluster API kubeconfig Secrets.
	SecretDataClusterAPIValue = "value"

	// DefaultLocalLocationID is the default region ID registered when local_fallback is active.
	DefaultLocalLocationID = "local"
	// DefaultLocalDisplayName is the default display name registered when local_fallback is active.
	DefaultLocalDisplayName = "Local"
)

type parsedClusterSecret struct {
	secretName   string
	locationID   string
	displayName  string
	labels       map[string]string
	capabilities map[string]struct{}
	inCluster    bool
	kubeconfig   []byte
	fingerprint  [32]byte
}

func parseClusterSecret(sec *corev1.Secret) (parsedClusterSecret, error) {
	locationID := strings.TrimSpace(sec.Labels[LabelLocation])
	if locationID == "" {
		return parsedClusterSecret{}, fmt.Errorf("missing required label %q", LabelLocation)
	}
	if errs := validation.IsDNS1123Label(locationID); len(errs) > 0 {
		return parsedClusterSecret{}, fmt.Errorf("invalid %q %q: %s", LabelLocation, locationID, strings.Join(errs, "; "))
	}

	capabilities := make(map[string]struct{})
	for k, v := range sec.Labels {
		if !strings.HasPrefix(k, LabelCapabilityPrefix) || v != "true" {
			continue
		}
		product := strings.TrimSpace(strings.TrimPrefix(k, LabelCapabilityPrefix))
		if product != "" {
			capabilities[product] = struct{}{}
		}
	}

	displayName := strings.TrimSpace(sec.Annotations[AnnotationDisplayName])
	if displayName == "" {
		displayName = locationID
	}

	var locLabels map[string]string
	if rawLabels := strings.TrimSpace(sec.Annotations[AnnotationLocationLabels]); rawLabels != "" {
		if err := json.Unmarshal([]byte(rawLabels), &locLabels); err != nil {
			return parsedClusterSecret{}, fmt.Errorf("invalid %q JSON: %w", AnnotationLocationLabels, err)
		}
	}

	inCluster := sec.Labels[LabelInCluster] == "true"
	var kubeconfig []byte
	if !inCluster {
		kubeconfig = sec.Data[SecretDataKubeconfig]
		if len(kubeconfig) == 0 {
			kubeconfig = sec.Data[SecretDataClusterAPIValue]
		}
		if len(kubeconfig) == 0 {
			return parsedClusterSecret{}, errors.New("missing kubeconfig data (expected key \"kubeconfig\" or \"value\")")
		}
	}

	h := sha256.New()
	if inCluster {
		_, _ = h.Write([]byte{1})
	} else {
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(kubeconfig)
	}
	var fp [32]byte
	copy(fp[:], h.Sum(nil))

	return parsedClusterSecret{
		secretName:   sec.Name,
		locationID:   locationID,
		displayName:  displayName,
		labels:       locLabels,
		capabilities: capabilities,
		inCluster:    inCluster,
		kubeconfig:   kubeconfig,
		fingerprint:  fp,
	}, nil
}
